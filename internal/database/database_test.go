package database

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestOpenFile(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "书架与#标签", "lightbook.db")
	db, err := Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode = %q, %v", mode, err)
	}
	var fk, wait, sync int
	for _, check := range []struct {
		name string
		out  *int
		want int
	}{{"foreign_keys", &fk, 1}, {"busy_timeout", &wait, 5000}, {"synchronous", &sync, 2}} {
		if err := db.QueryRow("PRAGMA " + check.name).Scan(check.out); err != nil || *check.out != check.want {
			t.Fatalf("%s = %d, %v", check.name, *check.out, err)
		}
	}
	if _, err := db.Exec("CREATE TABLE probe (v TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if stat, err := os.Stat(filename); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && stat.Mode().Perm() != 0600 {
		t.Fatalf("file mode = %v", stat.Mode().Perm())
	}
}

func TestIndependentMemoryDatabases(t *testing.T) {
	a, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := a.Exec("CREATE TABLE probe (v INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Exec("SELECT v FROM probe"); err == nil {
		t.Fatal("separate memory databases must not share tables")
	}
}

func TestOpenReadOnlyAndAdminSessionsReadDB(t *testing.T) {
	for _, invalid := range []string{"", ":memory:"} {
		if db, err := OpenReadOnly(invalid); err == nil {
			_ = db.Close()
			t.Fatalf("OpenReadOnly(%q) unexpectedly succeeded", invalid)
		}
	}
	filename := filepath.Join(t.TempDir(), "lightbook.db")
	rw, err := Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer rw.Close()
	if _, err := rw.Exec("CREATE TABLE probe (v TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Exec("INSERT INTO probe (v) VALUES ('ok')"); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	var wait, queryOnly, rwTempStore, roTempStore int
	if err := rw.QueryRow("PRAGMA temp_store").Scan(&rwTempStore); err != nil || rwTempStore != 2 {
		t.Fatalf("rw temp_store = %d, %v", rwTempStore, err)
	}
	if err := ro.QueryRow("PRAGMA temp_store").Scan(&roTempStore); err != nil || roTempStore != 2 {
		t.Fatalf("ro temp_store = %d, %v", roTempStore, err)
	}
	if err := ro.QueryRow("PRAGMA busy_timeout").Scan(&wait); err != nil || wait != 5000 {
		t.Fatalf("busy_timeout = %d, %v", wait, err)
	}
	if err := ro.QueryRow("PRAGMA query_only").Scan(&queryOnly); err != nil || queryOnly != 1 {
		t.Fatalf("query_only = %d, %v", queryOnly, err)
	}
	var got string
	if err := ro.QueryRow("SELECT v FROM probe").Scan(&got); err != nil || got != "ok" {
		t.Fatalf("read = %q, %v", got, err)
	}
	if _, err := ro.Exec("INSERT INTO probe (v) VALUES ('nope')"); err == nil {
		t.Fatal("read-only connection allowed a write")
	}

	sessions, err := OpenAdminSessions(rw, "secret-password")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	token := sha256.Sum256([]byte("session-token"))
	if err := sessions.Store(ctx, token, nil, now, now.Add(time.Hour), 4); err != nil {
		t.Fatal(err)
	}
	sessions.SetReadDB(ro)
	if valid, err := sessions.Valid(ctx, token, now); err != nil || !valid {
		t.Fatalf("Valid via readDB = %v, %v", valid, err)
	}
	if err := sessions.Revoke(ctx, token); err != nil {
		t.Fatal(err)
	}
	if valid, err := sessions.Valid(ctx, token, now); err != nil || valid {
		t.Fatalf("revoked session Valid via readDB = %v, %v", valid, err)
	}
}
