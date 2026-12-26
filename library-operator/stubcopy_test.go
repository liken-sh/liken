package main

// stubcopy_test.go has the copies of a store that answer as a test says.

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

// catalogOver is a catalog that keeps the marks of a walk in the copy itself.
func catalogOver(held interface {
	storeCopy
	markStore
}) *Catalog {
	return &Catalog{copy: held, marks: held}
}

// stubCopy answers each write and each read with the function of the test. A
// nil write takes every row, and a nil read finds none.
type stubCopy struct {
	mutex sync.Mutex
	write func(statements []statement) (int, error)
	read  func(read statement) ([][]any, error)
}

func (s *stubCopy) apply(_ context.Context, statements []statement) (writeMade, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.write == nil {
		return writeMade{applied: len(statements)}, nil
	}
	applied, err := s.write(statements)
	return writeMade{applied: applied}, err
}

func (s *stubCopy) query(_ context.Context, read statement, columns func([]string), row func([]any) error) (cursor, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.read == nil {
		return cursor{}, nil
	}
	rows, err := s.read(read)
	if err != nil {
		return cursor{}, err
	}
	for _, cells := range rows {
		if err := row(cells); err != nil {
			return cursor{}, err
		}
	}
	return cursor{}, nil
}

func (s *stubCopy) follow(ctx context.Context, _ string, _ cursor, _, _ func()) error {
	return s.idle(ctx)
}

func (s *stubCopy) subscribe(ctx context.Context, _ statement, _ func(), _ func([]string, []any, bool)) error {
	return s.idle(ctx)
}

func (s *stubCopy) idle(ctx context.Context) error {
	if _, err := s.query(ctx, statement{}, nil, func([]any) error { return nil }); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

func (s *stubCopy) catchUp(ctx context.Context) (cursor, error) {
	return s.query(ctx, statement{}, nil, func([]any) error { return nil })
}

func (s *stubCopy) waitDurable(ctx context.Context, _ writeMade, _ func(storeRow) bool) error {
	return ctx.Err()
}

// refusingEverything is a catalog that answers nothing.
func refusingEverything() *Catalog {
	return catalogOver(&stubCopy{
		write: func([]statement) (int, error) { return 0, errRefused },
		read:  func(statement) ([][]any, error) { return nil, errRefused },
	})
}

// The kinds of a call that a proxyCatalog can refuse.
const (
	callWrite     = "write"
	callRead      = "read"
	callSubscribe = "subscribe"
)

// proxyCopy hands each call to the copy behind it, or refuses it.
type proxyCopy struct {
	storeCopy
	refuse func(call, said string) bool
	posted func([]statement)
}

// proxyCatalog is the catalog with some calls refused, so a test drives one
// failed write in the middle of a Job. said is the SQL with its parameters.
func proxyCatalog(t *testing.T, catalog *Catalog, refuse func(call, said string) bool) *Catalog {
	t.Helper()
	return catalogOver(&proxyCopy{storeCopy: catalog.copy, refuse: refuse, posted: func([]statement) {}})
}

// recordingProxy is the catalog, with a recorder of every statement written.
func recordingProxy(t *testing.T, catalog *Catalog) (*Catalog, *catalogRecorder) {
	t.Helper()
	recorder := &catalogRecorder{}
	return catalogOver(&proxyCopy{storeCopy: catalog.copy, posted: recorder.record,
		refuse: func(string, string) bool { return false }}), recorder
}

func (p *proxyCopy) apply(ctx context.Context, statements []statement) (writeMade, error) {
	if p.refuse(callWrite, fmt.Sprint(statements)) {
		return writeMade{}, errRefused
	}
	p.posted(statements)
	return p.storeCopy.apply(ctx, statements)
}

func (p *proxyCopy) query(ctx context.Context, read statement, columns func([]string), row func([]any) error) (cursor, error) {
	if p.refuse(callRead, fmt.Sprint(read)) {
		return cursor{}, errRefused
	}
	return p.storeCopy.query(ctx, read, columns, row)
}

func (p *proxyCopy) subscribe(ctx context.Context, read statement, ready func(), row func([]string, []any, bool)) error {
	if p.refuse(callSubscribe, fmt.Sprint(read)) {
		return errRefused
	}
	return p.storeCopy.subscribe(ctx, read, ready, row)
}
