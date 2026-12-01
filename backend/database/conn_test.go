package database

import "testing"

func TestRebindDollar(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"none", "SELECT 1", "SELECT 1"},
		{"simple", "SELECT * FROM t WHERE a = ? AND b = ?", "SELECT * FROM t WHERE a = $1 AND b = $2"},
		{"values", "INSERT INTO t (a, b, c) VALUES (?, ?, ?)", "INSERT INTO t (a, b, c) VALUES ($1, $2, $3)"},
		{"string literal", "SELECT '?' , ? FROM t WHERE x = 'a''?b'", "SELECT '?' , $1 FROM t WHERE x = 'a''?b'"},
		{"quoted identifier", `SELECT "we?rd" FROM t WHERE a = ?`, `SELECT "we?rd" FROM t WHERE a = $1`},
		{"line comment", "SELECT ? -- what?\nFROM t WHERE a = ?", "SELECT $1 -- what?\nFROM t WHERE a = $2"},
		{"block comment", "SELECT /* ? */ ? FROM t", "SELECT /* ? */ $1 FROM t"},
		{"ten params", "?,?,?,?,?,?,?,?,?,?", "$1,$2,$3,$4,$5,$6,$7,$8,$9,$10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rebindDollar(tt.in); got != tt.want {
				t.Errorf("rebindDollar(%q)\n got %q\nwant %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestRebindOnlyForPostgres(t *testing.T) {
	old := dbType
	t.Cleanup(func() { dbType = old })

	q := "SELECT ? FROM t"
	for _, typ := range []DBType{DBTypeSQLite, DBTypeMySQL} {
		dbType = typ
		if got := rebind(q); got != q {
			t.Errorf("%s: rebind changed the query to %q", typ, got)
		}
	}
	dbType = DBTypePostgres
	if got := rebind(q); got != "SELECT $1 FROM t" {
		t.Errorf("postgres: rebind = %q", got)
	}
}

func TestPostgresURLEscapesCredentials(t *testing.T) {
	got := postgresURL(PostgresConfig{
		Host: "db.example", Port: 5432, User: "app", Password: "p@ss/w:rd?#",
		SSLMode: "verify-full", SSLRootCert: "/etc/postgres-tls/ca.crt",
	}, "rym")
	want := "postgres://app:p%40ss%2Fw%3Ard%3F%23@db.example:5432/rym?sslmode=verify-full&sslrootcert=%2Fetc%2Fpostgres-tls%2Fca.crt"
	if got != want {
		t.Errorf("postgresURL\n got %s\nwant %s", got, want)
	}
}
