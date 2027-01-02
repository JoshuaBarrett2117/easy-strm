package pgtest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"sync/atomic"
	"testing"

	"github.com/lib/pq"
)

// Counter 统计经计数连接池发往 PostgreSQL 的调用次数（语句、开启/提交/回滚事务各计 1 次），用于度量往返次数。
type Counter struct{ n atomic.Int64 }

// Load 返回累计次数。
func (c *Counter) Load() int64 { return c.n.Load() }

// Reset 清零。
func (c *Counter) Reset() { c.n.Store(0) }

// OpenCounted 用同一连接串打开一个计数连接池，测试结束时关闭。
func OpenCounted(t testing.TB, dsn string) (*sql.DB, *Counter) {
	t.Helper()
	base, err := pq.NewConnector(dsn)
	if err != nil {
		t.Fatal(err)
	}
	counter := &Counter{}
	database := sql.OpenDB(countingConnector{base: base, counter: counter})
	t.Cleanup(func() { _ = database.Close() })
	return database, counter
}

type countingConnector struct {
	base    driver.Connector
	counter *Counter
}

func (c countingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &countingConn{Conn: conn, counter: c.counter}, nil
}

func (c countingConnector) Driver() driver.Driver { return c.base.Driver() }

type countingConn struct {
	driver.Conn
	counter *Counter
}

type countingTx struct {
	driver.Tx
	counter *Counter
}

func (t countingTx) Commit() error   { t.counter.n.Add(1); return t.Tx.Commit() }
func (t countingTx) Rollback() error { t.counter.n.Add(1); return t.Tx.Rollback() }

func (c *countingConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	c.counter.n.Add(1)
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return countingTx{Tx: tx, counter: c.counter}, nil
}

func (c *countingConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.counter.n.Add(1)
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func (c *countingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.counter.n.Add(1)
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func (c *countingConn) Ping(ctx context.Context) error {
	if p, ok := c.Conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *countingConn) ResetSession(ctx context.Context) error {
	if r, ok := c.Conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *countingConn) IsValid() bool {
	if v, ok := c.Conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

func (c *countingConn) CheckNamedValue(v *driver.NamedValue) error {
	if checker, ok := c.Conn.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(v)
	}
	return driver.ErrSkip
}
