package main

import (
	"context"
	"database/sql"
	"time"

	"cups-web/internal/store"
)

const legacyBatchCheckpoint = "批次未完成，请核实打印机后再恢复任务"

// Older versions used running for both checkpoints and in-flight submissions.
func scheduledRecoveryStatus(task store.ScheduledPrint) string {
	if len(task.Files) > 0 && task.LastStatus == "running" && task.LastError == legacyBatchCheckpoint {
		return "interrupted"
	}
	return task.LastStatus
}

func needsPhotoConfirmation(task store.ScheduledPrint) bool {
	return len(task.Files) > 0 && !task.Enabled && scheduledRecoveryStatus(task) == "running" && !scheduledQueueComplete(task)
}

// A retry belongs to the interrupted occurrence and consumes no schedule point.
func retryScheduledPhoto(s *store.Store, uploads string, task store.ScheduledPrint, executor func(*store.Store, string, store.ScheduledPrint) (string, error)) error {
	task.PhotosPerRun = 1
	return executeScheduledBatch(s, uploads, task, time.Now(), executor)
}

// Called with the task lock held after reloading the current submission.
// Older claims may have an empty timestamp, so an omitted claim is distinct.
func validScheduledAction(task store.ScheduledPrint, action, claim string, hasClaim bool) bool {
	if !needsPhotoConfirmation(task) {
		return action == ""
	}
	return (action == "confirm" || action == "retry") && hasClaim && claim == task.LastRunAt
}

func confirmScheduledPhoto(ctx context.Context, s *store.Store, task store.ScheduledPrint) error {
	file, err := selectedScheduledFile(task)
	if err != nil {
		return err
	}
	recordScheduledExecution(&task, time.Now(), file.Filename, "confirmed", "")
	return s.WithTx(ctx, false, func(tx *sql.Tx) error { return store.SaveScheduledExecution(ctx, tx, &task) })
}
