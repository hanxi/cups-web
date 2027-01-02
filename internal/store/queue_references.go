package store

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
)

type QueueReferences struct {
	Schedules int `json:"schedules"`
	Presets   int `json:"presets"`
}

// CountQueueReferences includes paused schedules and all users. Group by the
// case-insensitive CUPS name because several hosts can refer to one queue.
func CountQueueReferences(ctx context.Context, tx *sql.Tx) (map[string]QueueReferences, error) {
	rows, err := tx.QueryContext(ctx, `
 SELECT printer_uri, count(*), 0 FROM scheduled_prints GROUP BY printer_uri
 UNION ALL
 SELECT uri, 0, count(*) FROM (
   SELECT CASE WHEN json_valid(settings_json) THEN json_extract(settings_json, '$.printerUri') END AS uri
   FROM print_presets
 ) WHERE typeof(uri)='text' GROUP BY uri`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]QueueReferences{}
	for rows.Next() {
		var uri string
		var schedules, presets int
		if err := rows.Scan(&uri, &schedules, &presets); err != nil {
			return nil, err
		}
		u, err := url.Parse(uri)
		if err != nil {
			if schedules > 0 {
				return nil, err
			}
			continue // A malformed personal preset cannot prevent administration.
		}
		path := strings.TrimRight(strings.ToLower(u.Path), "/")
		if _, name, ok := strings.Cut(path, "/printers/"); ok {
			count := counts[name]
			count.Schedules += schedules
			count.Presets += presets
			counts[name] = count
		}
	}
	return counts, rows.Err()
}
