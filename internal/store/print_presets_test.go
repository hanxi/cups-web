package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestPrintPresetDefaultColumnMigration(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "presets.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var preset PrintPreset
	if err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
		user, err := CreateUser(ctx, tx, CreateUserInput{Username: "test", PasswordHash: "unused", Role: RoleUser})
		if err != nil {
			return err
		}
		preset, err = CreatePrintPreset(ctx, tx, user.ID, "旧预置", `{"copies":1}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Recreate the old print_presets schema without the default flag.
	if _, err := s.DB.ExecContext(ctx, "ALTER TABLE print_presets DROP COLUMN is_default"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}

	var columns int
	if err := s.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('print_presets') WHERE name = 'is_default'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 1 {
		t.Fatalf("is_default column count = %d", columns)
	}

	if err := s.WithTx(ctx, true, func(tx *sql.Tx) error {
		loaded, err := GetPrintPreset(ctx, tx, preset.ID, preset.UserID)
		if err != nil {
			return err
		}
		if loaded.IsDefault {
			t.Fatal("legacy preset marked as default")
		}
		list, err := ListPrintPresetsByUser(ctx, tx, preset.UserID)
		if err != nil {
			return err
		}
		if len(list) != 1 || list[0].IsDefault {
			t.Fatalf("legacy list = %+v", list)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
