package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/csjony/go-ledger/internal/ledger"
)

const keysUsage = `usage:
  server keys create -name NAME -scopes read,write,admin
  server keys list
  server keys revoke ID`

// command runs a subcommand against the same database as the server. Keys are made here
// and not over HTTP, so a stolen key can't make more of itself.
func command(args []string, out io.Writer) error {
	if len(args) < 2 || args[0] != "keys" {
		return errors.New(keysUsage)
	}
	dsn, err := databaseURL()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	l := ledger.New(pool)
	if err := l.Migrate(ctx); err != nil {
		return err
	}
	return keys(ctx, l, args[1], args[2:], out)
}

func keys(ctx context.Context, l *ledger.Ledger, verb string, args []string, out io.Writer) error {
	switch verb {
	case "create":
		flags := flag.NewFlagSet("keys create", flag.ContinueOnError)
		name := flags.String("name", "", "what uses this key, e.g. checkout")
		scopes := flags.String("scopes", ledger.ScopeRead, "comma-separated: read, write, admin")
		if err := flags.Parse(args); err != nil {
			return err
		}
		key, k, err := l.CreateKey(ctx, *name, strings.Split(*scopes, ","))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s\n\nKey %d for %s (%s). It is shown this once; only its hash is stored.\n",
			key, k.ID, k.Name, strings.Join(k.Scopes, ", "))
		return nil
	case "list":
		ks, err := l.ListKeys(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tKEY\tSCOPES\tCREATED\tLAST USED\tSTATE")
		for _, k := range ks {
			used, state := "never", "active"
			if k.LastUsedAt != nil {
				used = k.LastUsedAt.UTC().Format("2006-01-02 15:04")
			}
			if k.RevokedAt != nil {
				state = "revoked"
			}
			fmt.Fprintf(w, "%d\t%s\t%s…\t%s\t%s\t%s\t%s\n", k.ID, k.Name, k.Prefix, strings.Join(k.Scopes, ","),
				k.CreatedAt.UTC().Format("2006-01-02"), used, state)
		}
		return w.Flush()
	case "revoke":
		if len(args) != 1 {
			return errors.New(keysUsage)
		}
		id, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return errors.New(keysUsage)
		}
		if err := l.RevokeKey(ctx, id); err != nil {
			return fmt.Errorf("key %d: %w", id, err)
		}
		fmt.Fprintf(out, "Key %d is revoked.\n", id)
		return nil
	}
	return errors.New(keysUsage)
}
