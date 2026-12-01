package database

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

// Conn wraps *sql.DB so that repositories can write every query with '?'
// placeholders regardless of the database in use. For PostgreSQL, which only
// understands $1, $2, ..., the query text is rewritten before it reaches the
// driver; SQLite and MySQL receive it unchanged.
//
// Every method of *sql.DB that takes query text is overridden here. The
// embedded *sql.DB still provides the rest (Ping, Close, SetMaxOpenConns, ...).
type Conn struct {
	*sql.DB
}

// Tx wraps *sql.Tx with the same placeholder rewriting as Conn.
type Tx struct {
	*sql.Tx
}

func (c *Conn) Exec(query string, args ...any) (sql.Result, error) {
	return c.DB.Exec(rebind(query), args...)
}

func (c *Conn) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return c.DB.ExecContext(ctx, rebind(query), args...)
}

func (c *Conn) Query(query string, args ...any) (*sql.Rows, error) {
	return c.DB.Query(rebind(query), args...)
}

func (c *Conn) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return c.DB.QueryContext(ctx, rebind(query), args...)
}

func (c *Conn) QueryRow(query string, args ...any) *sql.Row {
	return c.DB.QueryRow(rebind(query), args...)
}

func (c *Conn) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return c.DB.QueryRowContext(ctx, rebind(query), args...)
}

func (c *Conn) Prepare(query string) (*sql.Stmt, error) {
	return c.DB.Prepare(rebind(query))
}

func (c *Conn) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return c.DB.PrepareContext(ctx, rebind(query))
}

func (c *Conn) Begin() (*Tx, error) {
	tx, err := c.DB.Begin()
	if err != nil {
		return nil, err
	}
	return &Tx{tx}, nil
}

func (c *Conn) BeginTx(ctx context.Context, opts *sql.TxOptions) (*Tx, error) {
	tx, err := c.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &Tx{tx}, nil
}

func (t *Tx) Exec(query string, args ...any) (sql.Result, error) {
	return t.Tx.Exec(rebind(query), args...)
}

func (t *Tx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.Tx.ExecContext(ctx, rebind(query), args...)
}

func (t *Tx) Query(query string, args ...any) (*sql.Rows, error) {
	return t.Tx.Query(rebind(query), args...)
}

func (t *Tx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.Tx.QueryContext(ctx, rebind(query), args...)
}

func (t *Tx) QueryRow(query string, args ...any) *sql.Row {
	return t.Tx.QueryRow(rebind(query), args...)
}

func (t *Tx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return t.Tx.QueryRowContext(ctx, rebind(query), args...)
}

func (t *Tx) Prepare(query string) (*sql.Stmt, error) {
	return t.Tx.Prepare(rebind(query))
}

func (t *Tx) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return t.Tx.PrepareContext(ctx, rebind(query))
}

// rebind rewrites '?' placeholders to the active dialect's syntax.
func rebind(query string) string {
	if dbType != DBTypePostgres {
		return query
	}
	return rebindDollar(query)
}

// rebindDollar replaces each '?' placeholder with $1, $2, ... in order.
// A '?' inside a single-quoted string literal, a double-quoted identifier or
// a comment is left alone.
func rebindDollar(query string) string {
	if !strings.Contains(query, "?") {
		return query
	}

	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	for i := 0; i < len(query); i++ {
		c := query[i]
		switch {
		case c == '\'' || c == '"':
			// Copy the quoted section verbatim; a doubled quote is an escape
			// and keeps the section open.
			end := i + 1
			for end < len(query) {
				if query[end] == c {
					if end+1 < len(query) && query[end+1] == c {
						end += 2
						continue
					}
					break
				}
				end++
			}
			if end >= len(query) {
				end = len(query) - 1
			}
			b.WriteString(query[i : end+1])
			i = end
		case c == '-' && i+1 < len(query) && query[i+1] == '-':
			end := strings.IndexByte(query[i:], '\n')
			if end < 0 {
				end = len(query) - i - 1
			}
			b.WriteString(query[i : i+end+1])
			i += end
		case c == '/' && i+1 < len(query) && query[i+1] == '*':
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				b.WriteString(query[i:])
				return b.String()
			}
			b.WriteString(query[i : i+2+end+2])
			i += 2 + end + 1
		case c == '?':
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// InsertReturningID executes an INSERT into a table with an "id" column and
// returns the id of the new row. PostgreSQL has no LastInsertId, so there the
// statement gets a RETURNING clause instead.
func InsertReturningID(query string, args ...any) (int64, error) {
	if dbType == DBTypePostgres {
		var id int64
		if err := DB.QueryRow(query+" RETURNING id", args...).Scan(&id); err != nil {
			return 0, err
		}
		return id, nil
	}

	result, err := DB.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}
