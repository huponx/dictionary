// Package cleanup is the housekeeping of dictionary-worker: it deletes what is no longer needed (words that left
// the list, the old review log, unused or orphan files, expired export jobs and deck links) every interval.
package cleanup

import (
	"context"
	"errors"
	"github.com/huponx/gocommon/identityclient"
	"time"

	"github.com/huponx/dictionary/internal/filestore"
	"github.com/huponx/dictionary/internal/service"
	"github.com/huponx/dictionary/internal/settings"
	"github.com/huponx/dictionary/internal/store"
	"go.uber.org/zap"
)

// reviewLogKeep is how long the log of the reviews stays (the optimizer reads the latest ones).
const reviewLogKeep = 24 * 30 * 24 * time.Hour

// Config is what the cleanup needs of the configuration.
type Config struct {
	// Interval is the period of the cleanup; UnusedFileAge, OrphanSweepEvery and OrphanFileAge are described
	// in appconfig.Storage.
	Interval         time.Duration
	UnusedFileAge    time.Duration
	OrphanSweepEvery time.Duration
	OrphanFileAge    time.Duration

	// The limits of the purge of one tick (users, rows of a batch, batches of a user, time) take defaults when 0.
	PurgeUsers   int
	PurgeBatch   int
	PurgeBatches int
	PurgeBudget  time.Duration

	// Retention is the default of the retention of the words that left the list, the rest the defaults of the
	// system settings the retention is read from.
	Retention                 time.Duration
	MaxSavedWords             int
	ExportMaxBytes            int
	ExportPartMaxBytes        int
	ExportMaxBytesCeiling     int
	ExportPartMaxBytesCeiling int
}

// Cleaner runs the cleanup. Files and Audio are nil when the volume of the files is not configured.
type Cleaner struct {
	Store        *store.Store
	Service      *service.Service
	Files, Audio *filestore.Store
	// Exports is the volume of the export parts (the purge deletes the directory of a deleted user in the three).
	Exports *filestore.Store
	Config  Config
	Log     *zap.Logger
	// Purger is identity as seen by the purge of deleted accounts (nil: the purge does not run).
	Purger identityclient.Purger

	// purgeAfter is the user the next list of deleted users starts after ("" from the beginning); it moves on so
	// that users whose purge needs more ticks do not crowd out the others.
	purgeAfter string
	// beforeComplete is a seam for tests: it runs after the batches and before the check that nothing is left.
	beforeComplete func(ctx context.Context, userID string)
}

// cleanupBatch is the number of rows one DELETE removes.
const cleanupBatch = 500

// forceFileAge is the youngest a file may be for a forced cleanup to delete it: an upload that no word holds yet may
// be on its way to one (the editor saves the card after the file), so the age of the files is lowered to this, not to 0.
const forceFileAge = time.Hour

// fileAge is the age the files must have to be deleted: the configured one, or at most forceFileAge when forced.
func fileAge(configured time.Duration, force bool) time.Duration {
	if force && configured > forceFileAge {
		return forceFileAge
	}
	return configured
}

// retention is how long a word that left the list is kept: the system setting of the administrators, or the
// default of the configuration (DICTIONARY_EXPORTED_RETENTION) when the settings cannot be read or hold none.
func retention(ctx context.Context, st *store.Store, cfg Config, log *zap.Logger) time.Duration {
	def := settings.Defaults(cfg.MaxSavedWords, int(cfg.Retention/time.Hour)).
		WithExportLimits(cfg.ExportMaxBytes, cfg.ExportPartMaxBytes, cfg.ExportMaxBytesCeiling, cfg.ExportPartMaxBytesCeiling)
	rows, err := st.Settings(ctx)
	if err != nil {
		log.Warn("read settings for the cleanup, using the default retention", zap.Error(err))
		return cfg.Retention
	}
	return time.Duration(settings.FromRows(rows, def).ExportedRetentionHours) * time.Hour
}

// reconcileBatch is the number of users whose counters are recomputed per cleanup tick.
const reconcileBatch = 50

// reconcileCounters recomputes the counters of one batch of users and logs the ones that were wrong. It returns the
// cursor for the next call.
func reconcileCounters(ctx context.Context, st *store.Store, after string, log *zap.Logger) string {
	next, fixed, err := st.ReconcileCounters(ctx, after, reconcileBatch)
	if err != nil {
		log.Warn("reconcile listed counters", zap.Error(err))
		return after
	}
	for u, was := range fixed {
		log.Warn("counter was wrong and is fixed", zap.String("user", u),
			zap.Int64("listed was", was.Listed), zap.Int64("content bytes was", was.ContentBytes),
			zap.Int64("image bytes was", was.ImageBytes), zap.Int64("audio bytes was", was.AudioBytes))
	}
	return next
}

// Result is what one pass of the cleanup deleted.
type Result struct {
	// Words are the words that left the list longer ago than the retention; Images and Audio the rows (and files)
	// of the files no word uses; OrphanImages and OrphanAudio the files without a row (only when the pass sweeps).
	Words                                    int64
	Images, Audio, OrphanImages, OrphanAudio int
}

// Run runs the cleanup every Interval until ctx ends. Words still in the list are never deleted. Several replicas
// can run it at once.
func (c *Cleaner) Run(ctx context.Context) {
	t := time.NewTicker(c.Config.Interval)
	defer t.Stop()
	var reconcileAfter string // cursor of the counter check, one batch of users per tick
	lastSweep := time.Now()   // the first sweep of the files is a day after the start
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sweepDue := time.Since(lastSweep) >= c.Config.OrphanSweepEvery
			if sweepDue {
				lastSweep = time.Now()
			}
			c.Once(ctx, &reconcileAfter, sweepDue)
		}
	}
}

// Task is the handler of the cleanup an administrator asks for (service.TaskCleanup): one pass with the file sweep, no
// counter check (it has no cursor). Stopping before the pass is done is a failure; what it deleted is kept.
func (c *Cleaner) Task(ctx context.Context) (any, error) { return c.task(ctx, false) }

// TaskForce is the handler of the forced cleanup (service.TaskCleanupForce): the same pass, without waiting for the
// retention (see once).
func (c *Cleaner) TaskForce(ctx context.Context) (any, error) { return c.task(ctx, true) }

func (c *Cleaner) task(ctx context.Context, force bool) (any, error) {
	res := c.once(ctx, nil, true, force)
	out := service.CleanupResult{Words: res.Words, Images: res.Images, Audio: res.Audio, OrphanImages: res.OrphanImages, OrphanAudio: res.OrphanAudio}
	if err := ctx.Err(); err != nil {
		return out, errors.New("the worker stopped before the cleanup was done")
	}
	return out, nil
}

// Once is one pass of the cleanup: it deletes the words that left the list (an export took them out, or the user
// chose to remove them) longer ago than the retention, in batches, and the rest of the housekeeping. sweep says to
// delete the files and export parts that have no row too. reconcileAfter is the cursor of the counter check; nil
// skips the check (a pass asked for by an administrator has no cursor).
func (c *Cleaner) Once(ctx context.Context, reconcileAfter *string, sweep bool) Result {
	return c.once(ctx, reconcileAfter, sweep, false)
}

// once is Once; force does not wait for the retention: the words that left the list are deleted however recently,
// and the files need only be forceFileAge old (the unused ones and the orphans). What has its own limit stays: the
// the log of the reviews, and the expiry of the export jobs and deck links.
func (c *Cleaner) once(ctx context.Context, reconcileAfter *string, sweep, force bool) Result {
	st, svc, files, audio, cfg, log := c.Store, c.Service, c.Files, c.Audio, c.Config, c.Log
	var res Result
	keep := retention(ctx, st, cfg, log)
	if force {
		keep = 0
	}
	unusedAge, orphanAge := fileAge(cfg.UnusedFileAge, force), fileAge(cfg.OrphanFileAge, force)
	for {
		n, err := st.DeleteRemovedBefore(ctx, time.Now().Add(-keep), cleanupBatch)
		if err != nil {
			log.Warn("cleanup exported words", zap.Error(err))
			break
		}
		res.Words += n
		if n < cleanupBatch {
			break
		}
	}
	if res.Words > 0 {
		log.Info("exported words deleted", zap.Int64("count", res.Words), zap.Bool("force", force))
	}
	c.PurgeDeleted(ctx)
	cleanReviewLog(ctx, st, log)
	if reconcileAfter != nil {
		*reconcileAfter = reconcileCounters(ctx, st, *reconcileAfter, log)
	}
	if files != nil {
		res.Images = cleanImages(ctx, st, files, unusedAge, log)
		res.Audio = cleanAudio(ctx, st, audio, unusedAge, log)
		if sweep {
			res.OrphanImages = sweepOrphanFiles(ctx, "image", files, st.ExistingImageIDs, orphanAge, log)
			res.OrphanAudio = sweepOrphanFiles(ctx, "audio", audio, st.ExistingAudioIDs, orphanAge, log)
		}
	}
	if sweep {
		// the parts of the export jobs: a file written by a worker that died before it recorded the part
		if n, err := svc.SweepExportFiles(ctx, orphanAge, cleanupBatch); err != nil {
			log.Warn("sweep export files", zap.Error(err))
		} else if n > 0 {
			log.Info("orphan export files deleted", zap.Int("count", n))
		}
	}
	if n, err := svc.CleanExports(ctx, cleanupBatch); err != nil {
		log.Warn("cleanup export jobs", zap.Error(err))
	} else if n > 0 {
		log.Info("expired export jobs deleted", zap.Int("count", n))
	}
	if n, err := st.DeleteExpiredDeckLinks(ctx, time.Now()); err != nil {
		log.Warn("cleanup deck links", zap.Error(err))
	} else if n > 0 {
		log.Info("expired deck links deleted", zap.Int64("count", n))
	}
	return res
}

// cleanImages deletes the images no word uses (their rows first, then their files), in batches.
func cleanImages(ctx context.Context, st *store.Store, files *filestore.Store, unusedAge time.Duration, log *zap.Logger) int {
	var total int
	for {
		rows, err := st.DeleteUnusedImages(ctx, time.Now().Add(-unusedAge), cleanupBatch)
		if err != nil {
			log.Warn("cleanup images", zap.Error(err))
			break
		}
		for _, im := range rows {
			if err := files.Remove(im.UserID, im.ID, filestore.Ext(im.ContentType)); err != nil {
				// the row is gone: the sweep of orphan files deletes the file later
				log.Warn("delete image file", zap.String("id", im.ID), zap.Error(err))
			}
		}
		total += len(rows)
		if len(rows) < cleanupBatch {
			break
		}
	}
	if total > 0 {
		log.Info("unused images deleted", zap.Int("count", total))
	}
	return total
}

// cleanAudio deletes the audio files no word uses (their rows first, then their files), in batches.
func cleanAudio(ctx context.Context, st *store.Store, files *filestore.Store, unusedAge time.Duration, log *zap.Logger) int {
	var total int
	for {
		rows, err := st.DeleteUnusedAudio(ctx, time.Now().Add(-unusedAge), cleanupBatch)
		if err != nil {
			log.Warn("cleanup audio", zap.Error(err))
			break
		}
		for _, a := range rows {
			if err := files.Remove(a.UserID, a.ID, filestore.Ext(a.ContentType)); err != nil {
				// the row is gone: the sweep of orphan files deletes the file later
				log.Warn("delete audio file", zap.String("id", a.ID), zap.Error(err))
			}
		}
		total += len(rows)
		if len(rows) < cleanupBatch {
			break
		}
	}
	if total > 0 {
		log.Info("unused audio deleted", zap.Int("count", total))
	}
	return total
}

// sweepOrphanFiles deletes the files of the volume (kind: "image" or "audio") that have no row; existing tells
// which of some ids have one.
func sweepOrphanFiles(ctx context.Context, kind string, files *filestore.Store, existing func(context.Context, []string) (map[string]bool, error), minAge time.Duration, log *zap.Logger) int {
	users, err := files.Users()
	if err != nil {
		log.Warn("sweep "+kind+" files", zap.Error(err))
		return 0
	}
	var total int
	for _, u := range users {
		if ctx.Err() != nil {
			return total
		}
		n, err := files.Orphans(u, minAge, cleanupBatch, func(fs []filestore.File) (map[string]bool, error) {
			ids := make([]string, len(fs))
			for i, f := range fs {
				ids[i] = f.ID
			}
			return existing(ctx, ids)
		})
		total += n
		if err != nil {
			log.Warn("sweep "+kind+" files", zap.String("user", u), zap.Error(err))
		}
	}
	if total > 0 {
		log.Info("orphan "+kind+" files deleted", zap.Int("count", total))
	}
	return total
}

// cleanReviewLog deletes the review log older than reviewLogKeep, in batches (the log is append-only in time).
func cleanReviewLog(ctx context.Context, st *store.Store, log *zap.Logger) {
	var total int64
	for {
		n, err := st.DeleteReviewLogsBefore(ctx, time.Now().Add(-reviewLogKeep), 5000)
		if err != nil {
			log.Warn("cleanup review log", zap.Error(err))
			break
		}
		total += n
		if n < 5000 {
			break
		}
	}
	if total > 0 {
		log.Info("review log rows deleted", zap.Int64("count", total))
	}
}
