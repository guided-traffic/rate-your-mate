package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// PostgresConfig holds PostgreSQL connection configuration
type PostgresConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Database string

	// SSLMode is passed to the server as libpq sslmode: disable, allow,
	// prefer, require, verify-ca or verify-full.
	SSLMode string
	// SSLRootCert is the path to a CA certificate file. Required for
	// verify-ca and verify-full unless the system trust store suffices.
	SSLRootCert string

	// Connection pool configuration
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

// pgUndefinedDatabase is the SQLSTATE PostgreSQL returns when the requested
// database does not exist.
const pgUndefinedDatabase = "3D000"

// initPostgres initializes a PostgreSQL database connection
func initPostgres(cfg PostgresConfig) error {
	db, err := openPostgres(cfg, cfg.Database)
	if err != nil {
		return err
	}

	err = db.Ping()
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUndefinedDatabase {
		db.Close()
		if err := createPostgresDatabase(cfg); err != nil {
			return err
		}
		if db, err = openPostgres(cfg, cfg.Database); err != nil {
			return err
		}
		err = db.Ping()
	}
	if err != nil {
		db.Close()
		return fmt.Errorf("failed to ping PostgreSQL database: %w", err)
	}

	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	DB = &Conn{db}
	dbType = DBTypePostgres

	// Log connection info (without password)
	log.Printf("PostgreSQL database initialized: %s@%s:%d/%s (sslmode: %s)",
		cfg.User, cfg.Host, cfg.Port, cfg.Database, cfg.SSLMode)

	return nil
}

// openPostgres opens a connection pool to the given database. It does not
// connect yet; the first Ping does.
func openPostgres(cfg PostgresConfig, database string) (*sql.DB, error) {
	pgxCfg, err := pgx.ParseConfig(postgresURL(cfg, database))
	if err != nil {
		return nil, fmt.Errorf("invalid PostgreSQL configuration: %w", err)
	}
	return stdlib.OpenDB(*pgxCfg), nil
}

// postgresURL builds a connection URL. User and password are escaped by
// net/url, so they may contain any character.
func postgresURL(cfg PostgresConfig, database string) string {
	query := url.Values{}
	if cfg.SSLMode != "" {
		query.Set("sslmode", cfg.SSLMode)
	}
	if cfg.SSLRootCert != "" {
		query.Set("sslrootcert", cfg.SSLRootCert)
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(cfg.User, cfg.Password),
		Host:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Path:     "/" + database,
		RawQuery: query.Encode(),
	}
	return u.String()
}

// createPostgresDatabase creates the configured database through the
// "postgres" maintenance database. This needs the CREATEDB privilege; with a
// database provisioned by an operator (e.g. CloudNativePG) it already exists
// and this is never called.
func createPostgresDatabase(cfg PostgresConfig) error {
	db, err := openPostgres(cfg, "postgres")
	if err != nil {
		return err
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	stmt := "CREATE DATABASE " + pgx.Identifier{cfg.Database}.Sanitize()
	if _, err := db.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("database %q does not exist and could not be created: %w", cfg.Database, err)
	}

	log.Printf("Created PostgreSQL database '%s'", cfg.Database)
	return nil
}
