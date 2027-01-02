//go:build !cups_agent

package main

import (
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"

	"cups-web/internal/store"
	"github.com/gorilla/mux"
)

func TestQueueDeletionBlockedByScheduleBeforeProxy(t *testing.T) {
	db, user := scheduledTestStore(t)
	previous := appStore
	appStore = db
	t.Cleanup(func() { appStore = previous })
	insertScheduledTestTask(t, db, user)
	if err := db.WithTx(t.Context(), false, func(tx *sql.Tx) error {
		_, err := store.CreatePrintPreset(t.Context(), tx, user.ID, "office", `{"printerUri":"http://alias/printers/TEST"}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	counts, err := queueReferences(t.Context())
	if err != nil || counts["test"].Schedules != 1 || counts["test"].Presets != 1 {
		t.Fatalf("queue references: %v %v", counts, err)
	}
	t.Setenv("CUPS_WEB_DEPLOYMENT", "docker-web")
	t.Setenv("CUPS_AGENT", "1")
	router := mux.NewRouter()
	router.HandleFunc(queueActionPath, (&printerListCache{}).manageQueue).Methods("POST")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/drivers/manage/TEST/delete", nil))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "queue_scheduled") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
