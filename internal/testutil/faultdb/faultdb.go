// Package faultdb is SQLite with a step that fails, for tests of what happens when the disk is full
// or the index is damaged at any point of an operation.
package faultdb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

// ErrDisk is what the database says when a step fails.
var ErrDisk = errors.New("injected: the disk is full")

// Steps counts the statements, beginnings and ends of transactions of a database, and lets one fail.
type Steps struct {
	driver.Driver
	mu         sync.Mutex
	done, fail int
}

var drivers atomic.Int64

// New registers a driver of its own and returns its name for sql.Open. The driver "sqlite" has to be linked in.
func New() (name string, s *Steps, err error) {
	plain, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return "", nil, err
	}
	defer plain.Close()
	s = &Steps{Driver: plain.Driver()}
	name = fmt.Sprintf("faultdb-%d", drivers.Add(1))
	sql.Register(name, s)
	return name, s, nil
}

// Fail counts from 0 again and lets the n-th step fail, once; 0: none.
func (s *Steps) Fail(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done, s.fail = 0, n
}

// Done is the number of steps since Fail.
func (s *Steps) Done() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

func (s *Steps) step() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done++; s.done == s.fail {
		return ErrDisk
	}
	return nil
}

func (s *Steps) Open(name string) (driver.Conn, error) {
	c, err := s.Driver.Open(name)
	if err != nil {
		return nil, err
	}
	return &conn{c, s}, nil
}

type conn struct {
	driver.Conn
	s *Steps
}

func (c *conn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.s.step(); err != nil {
		return nil, err
	}
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
}

func (c *conn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.s.step(); err != nil {
		return nil, err
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}

func (c *conn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	if err := c.s.step(); err != nil {
		return nil, err
	}
	t, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
	if err != nil {
		return nil, err
	}
	return tx{t, c.s}, nil
}

type tx struct {
	driver.Tx
	s *Steps
}

func (t tx) Commit() error {
	if err := t.s.step(); err != nil {
		t.Tx.Rollback()
		return err
	}
	return t.Tx.Commit()
}
