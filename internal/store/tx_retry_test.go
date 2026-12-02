package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestRetryableWriteTx(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "retry.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	for _, cancelWhileBusy := range []bool{false, true} {
		name := "writer releases lock"
		if cancelWhileBusy {
			name = "request canceled while busy"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// Simulate an unrelated app transaction writing through a different connection.
			writer, err := s.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback()
			if _, err := writer.Exec("UPDATE users SET phone = ''"); err != nil {
				t.Fatal(err)
			}

			attempts := 0
			err = s.WithRetryableWriteTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
				attempts++
				if _, err := tx.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
					return err
				}
				if attempts == 2 {
					// Release only after the first attempt got SQLITE_BUSY.
					if err := writer.Rollback(); err != nil {
						return err
					}
				}
				_, err := tx.ExecContext(ctx, "UPDATE users SET phone = ''")
				if err != nil && cancelWhileBusy {
					cancel()
				}
				return err
			})
			if cancelWhileBusy {
				if !errors.Is(err, context.Canceled) || attempts != 1 {
					t.Fatalf("attempts=%d err=%v", attempts, err)
				}
			} else if err != nil || attempts != 2 {
				t.Fatalf("attempts=%d err=%v", attempts, err)
			}
		})
	}
	t.Run("application error rolls back and returns immediately", func(t *testing.T) {
		expected := errors.New("link refused")
		attempts := 0
		err := s.WithRetryableWriteTx(t.Context(), func(ctx context.Context, tx *sql.Tx) error {
			attempts++
			if _, err := CreateUser(ctx, tx, CreateUserInput{Username: "new-user", Role: RoleUser}); err != nil {
				return err
			}
			return expected
		})
		if !errors.Is(err, expected) || attempts != 1 {
			t.Fatalf("attempts=%d err=%v", attempts, err)
		}
		var count int
		if err := s.DB.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil || count != 0 {
			t.Fatalf("transaction not rolled back: count=%d err=%v", count, err)
		}
	})
}
