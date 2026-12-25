package notify_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	_ "modernc.org/sqlite"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

var errNewer = errors.New("the row has a newer position")

// save writes a row, and returns what a wait for it needs. When it writes again, a
// newer position stays, and it returns errNewer. It takes one connection from the
// pool, because all statements belong to one transaction.
func save(ctx context.Context, db *sql.DB, id string, position int, again bool) (e notify.Edits, err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return e, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return e, err
	}
	// After the commit, this fails and changes nothing.
	defer conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	if again {
		var found int
		err := conn.QueryRowContext(ctx, "SELECT position FROM plays WHERE id = ?", id).Scan(&found)
		if err == nil && found > position {
			return e, errNewer
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return e, err
		}
	}
	before, err := notify.ReadState(ctx, conn)
	if err != nil {
		return e, err
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO plays (id, position) VALUES (?, ?)
		 ON CONFLICT (id) DO UPDATE SET position = excluded.position`, id, position); err != nil {
		return e, err
	}
	after, err := notify.ReadState(ctx, conn)
	if err != nil {
		return e, err
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return notify.Edits{Site: before.Site, From: before.Seq, Through: after.Seq}, err
}

// A program writes a row and waits until it is safe. In a pod, db is
// database.sqlite in the volume, and agent is notify.New with the path of
// notify.sock next to it.
//
// When the copy got another site, the program writes the row again, even when it looks
// right.
func Example() {
	db := aCopy()
	defer db.Close()
	agent := notifytest.NewFor(func() notify.State { return stateOf(db) }).Client()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var err error
	for _, again := range []bool{false, true, true} {
		var edits notify.Edits
		if edits, err = save(ctx, db, "film-1", 90, again); err != nil {
			log.Fatal(err)
		}
		err = agent.Wait(ctx, edits)
		if refused, ok := errors.AsType[*notify.Error](err); !ok || refused.Reason != notify.SiteChanged {
			break
		}
	}
	if lost, ok := errors.AsType[*notify.OverwrittenError](err); ok {
		fmt.Println("Read the row again:", lost)
	} else if doubtful, ok := errors.AsType[*notify.DoubtfulError](err); ok {
		fmt.Println("The row had these contents already, and may not keep them:", doubtful)
	} else if refused, ok := errors.AsType[*notify.Error](err); ok {
		fmt.Println("The agent cannot tell:", refused.Message)
	} else if err != nil {
		fmt.Println("The write is on this node, and maybe not on others yet:", err)
	} else {
		fmt.Println("The write is durable")
	}
	// Output: The write is durable
}
