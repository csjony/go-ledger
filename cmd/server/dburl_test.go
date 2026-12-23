package main

import "testing"

func TestDatabaseURLFromNeon(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("NEON_URL", "postgresql://app:secret@ep-x.eu-central-1.aws.neon.tech/neondb?sslmode=require&channel_binding=require")
	t.Setenv("DEMO_DB", "ledger")
	got, err := databaseURL()
	if err != nil {
		t.Fatal(err)
	}
	want := "postgresql://app:secret@ep-x.eu-central-1.aws.neon.tech/ledger?sslmode=require"
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
