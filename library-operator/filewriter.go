package main

// filewriter.go is the one connection on which a program writes a SQLite
// file. A connection keeps its compiled statements, and that is most of the
// speed of a walk: SQLite compiles the triggers of a table together with each
// statement that writes it, which takes about ten times as long as the write.

import (
	"context"
	"database/sql"
	"database/sql/driver"
)

// maxKeptStatements bounds the compiled statements of one connection. The
// tables of the catalog need about 60. Some statements have as many
// placeholders as they have values, and each number of them is another text.
const maxKeptStatements = 200

type fileWriter struct {
	db *sql.DB
	// turn holds one token, which the goroutine that writes has. It guards the
	// two fields below.
	turn chan struct{}
	conn *sql.Conn
	kept map[string]*sql.Stmt
}

func newFileWriter(path string, pragmas ...string) *fileWriter {
	return &fileWriter{db: openFile(path, "", pragmas...), turn: make(chan struct{}, 1)}
}

func (w *fileWriter) close() {
	w.turn <- struct{}{}
	defer func() { <-w.turn }()
	w.drop()
	w.db.Close()
}

// transact runs do in one transaction. It starts with BEGIN IMMEDIATE,
// because a transaction that reads before it writes fails when another
// program wrote in between, and the busy timeout does not help then.
func (w *fileWriter) transact(ctx context.Context, do func(run runner) error) error {
	select {
	case w.turn <- struct{}{}:
		defer func() { <-w.turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := w.connect(ctx); err != nil {
		return err
	}
	err := w.inTransaction(ctx, do)
	if err != nil {
		w.drop()
	}
	return err
}

func (w *fileWriter) inTransaction(ctx context.Context, do func(run runner) error) error {
	if _, err := w.conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	if err := do(runner{conn: w.conn, kept: w.kept}); err != nil {
		return err
	}
	// A context that ends inside a COMMIT would leave open whether the
	// transaction is in the file.
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := w.conn.ExecContext(context.WithoutCancel(ctx), `COMMIT`)
	return err
}

func (w *fileWriter) connect(ctx context.Context) error {
	if w.conn != nil {
		return nil
	}
	conn, err := w.db.Conn(ctx)
	if err != nil {
		return err
	}
	w.conn, w.kept = conn, map[string]*sql.Stmt{}
	return nil
}

// drop closes the connection, and SQLite then rolls its open transaction
// back. After an error, this needs no knowledge of what state the connection
// is in. The error from Raw keeps the connection out of the pool.
func (w *fileWriter) drop() {
	if w.conn == nil {
		return
	}
	forget(w.kept)
	_ = w.conn.Raw(func(any) error { return driver.ErrBadConn })
	w.conn.Close()
	w.conn = nil
}

func forget(kept map[string]*sql.Stmt) {
	for text, compiled := range kept {
		compiled.Close()
		delete(kept, text)
	}
}

// runner runs statements in the transaction of a fileWriter.
type runner struct {
	conn *sql.Conn
	kept map[string]*sql.Stmt
}

// all returns how many rows the statements wrote.
func (r runner) all(ctx context.Context, statements []statement) (int, error) {
	applied := 0
	for _, each := range statements {
		compiled, err := r.compiled(ctx, each.sql)
		if err != nil {
			return 0, err
		}
		result, err := compiled.ExecContext(ctx, each.params...)
		if err != nil {
			return 0, err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		applied += int(rows)
	}
	return applied, nil
}

func (r runner) compiled(ctx context.Context, text string) (*sql.Stmt, error) {
	if compiled, kept := r.kept[text]; kept {
		return compiled, nil
	}
	if len(r.kept) >= maxKeptStatements {
		forget(r.kept)
	}
	compiled, err := r.conn.PrepareContext(ctx, text)
	if err != nil {
		return nil, err
	}
	r.kept[text] = compiled
	return compiled, nil
}
