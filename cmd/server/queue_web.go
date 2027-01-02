//go:build !cups_agent

package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"cups-web/internal/store"
	"github.com/gorilla/mux"
)

// Only Web can check references in SQLite, including other users' schedules.
func queueReferences(ctx context.Context) (map[string]store.QueueReferences, error) {
	var counts map[string]store.QueueReferences
	err := appStore.WithTx(ctx, true, func(tx *sql.Tx) error {
		var err error
		counts, err = store.CountQueueReferences(ctx, tx)
		return err
	})
	return counts, err
}

func queueReferencesHandler(w http.ResponseWriter, r *http.Request) {
	counts, err := queueReferences(r.Context())
	if err != nil {
		writeJSONError(w, 500, "queue_failed")
		return
	}
	writeJSON(w, counts)
}

func (c *printerListCache) manageQueue(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	if vars["action"] == "delete" {
		counts, err := queueReferences(r.Context())
		if err != nil {
			writeJSONError(w, 500, "queue_failed")
			return
		}
		if counts[strings.ToLower(vars["name"])].Schedules > 0 {
			writeJSONError(w, 409, "queue_scheduled")
			return
		}
	}
	defer func() {
		c.mu.Lock()
		c.expires = time.Time{}
		// An in-flight list predating this change must not repopulate the cache.
		c.pending = nil
		c.mu.Unlock()
	}()
	if useCUPSAgent() {
		driverProxy.ServeHTTP(w, r)
		return
	}
	deploymentFeature(queueAction, "drivers")(w, r)
}
