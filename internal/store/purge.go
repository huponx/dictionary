package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// The purge of the data of a deleted account (identity DeleteUser makes it appear in ListDeletedUsers, which the cleanup reads). A direct DELETE of
// the user would cascade over every table of the user in one statement; here each call deletes at most one batch, in
// its own short transaction, and identity deletes the user row last, once every service marked its data purged.

// purgeLockTimeout bounds the wait for a row lock of one batch (a replica or a request holding it gives up the
// batch, which is retried on the next tick).
const purgeLockTimeout = "5s"

// advisoryLock is the lock of SaveWord: "dictionary:"+user. The purge only tries it, and skips a user whose lock is
// taken (a save, or another replica purging the user).
const advisoryLock = `pg_try_advisory_xact_lock(hashtextextended($1, 0))`

// purgeSteps are the deletes of a user, in the order they can run: the saved words first (the references to the
// images and the audio, the review state and log and the category links go with them), then the images and the audio
// (the rows; the files are deleted by directory), the export jobs (their parts go with them), the categories, and the small
// tables last. A step with LIMIT deletes one batch ($2 rows).
var purgeSteps = []struct{ table, sql string }{
	{"saved_words", batchDelete("dictionary_saved_words")},
	{"images", batchDelete("dictionary_images")},
	{"audio", batchDelete("dictionary_audio")},
	{"export_jobs", batchDelete("dictionary_export_jobs")},
	{"categories", batchDelete("dictionary_categories")},
	{"deck_links", `DELETE FROM dictionary_deck_links WHERE user_id = $1 AND $2 > 0`},
	// no foreign key: the cascade would miss it
	{"review_bonus", `DELETE FROM dictionary_review_bonus WHERE user_id = $1 AND $2 > 0`},
	{"fsrs_params", `DELETE FROM dictionary_fsrs_params WHERE user_id = $1 AND $2 > 0`},
	{"user_stats", `DELETE FROM dictionary_user_stats WHERE user_id = $1 AND $2 > 0`},
}

// batchDelete deletes $2 rows of the user $1 of the table. The rows are picked once, by ctid (the ARRAY is evaluated
// before the delete): a join with a LIMIT subquery can be planned as a nested loop that reads the whole list of the
// user again for every row it deletes.
func batchDelete(table string) string {
	return `DELETE FROM ` + table + ` WHERE ctid = ANY (ARRAY(SELECT ctid FROM ` + table + ` WHERE user_id = $1 LIMIT $2))`
}

// PurgeStep deletes the next batch (at most batch rows) of the data of a user in one transaction and returns the
// table and the number of rows it deleted. clean is true (and n 0) when the user has no data left. busy is true when
// somebody else holds the lock of the user (a save, another replica); nothing was deleted then. The caller only passes
// users that identity lists as deleted.
func (s *Store) PurgeStep(ctx context.Context, userID string, batch int) (table string, n int64, clean, busy bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		ok, err := s.purgeLock(ctx, tx, userID)
		if err != nil {
			return err
		}
		if !ok {
			busy = true
			return nil
		}
		for _, st := range purgeSteps {
			tag, err := tx.Exec(ctx, st.sql, userID, batch)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				table, n = st.table, tag.RowsAffected()
				return nil
			}
		}
		clean = true
		return nil
	})
	return table, n, clean, busy, mapErr(err)
}

// purgeLock sets the lock timeout and tries the lock of the user; false when it is taken.
func (s *Store) purgeLock(ctx context.Context, tx pgx.Tx, userID string) (bool, error) {
	if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true)`, purgeLockTimeout); err != nil {
		return false, err
	}
	var ok bool
	err := tx.QueryRow(ctx, `SELECT `+advisoryLock, "dictionary:"+userID).Scan(&ok)
	return ok, err
}

// dictionaryEmpty is true when no table of the dictionary has a row of the user ($1).
const dictionaryEmpty = `NOT EXISTS (SELECT 1 FROM dictionary_saved_words WHERE user_id = $1)
	AND NOT EXISTS (SELECT 1 FROM dictionary_images WHERE user_id = $1)
	AND NOT EXISTS (SELECT 1 FROM dictionary_audio WHERE user_id = $1)
	AND NOT EXISTS (SELECT 1 FROM dictionary_export_jobs WHERE user_id = $1)
	AND NOT EXISTS (SELECT 1 FROM dictionary_categories WHERE user_id = $1)
	AND NOT EXISTS (SELECT 1 FROM dictionary_deck_links WHERE user_id = $1)
	AND NOT EXISTS (SELECT 1 FROM dictionary_review_bonus WHERE user_id = $1)
	AND NOT EXISTS (SELECT 1 FROM dictionary_fsrs_params WHERE user_id = $1)
	AND NOT EXISTS (SELECT 1 FROM dictionary_user_stats WHERE user_id = $1)`

// PurgeComplete tells whether the dictionary holds nothing of the user. It holds the lock of SaveWord while it looks,
// so a save cannot slip a row in between the check and the mark of identity that follows; false when rows were
// written after the purge (the purge then runs again) or when the lock is taken.
func (s *Store) PurgeComplete(ctx context.Context, userID string) (complete bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		ok, err := s.purgeLock(ctx, tx, userID)
		if err != nil || !ok {
			return err
		}
		return tx.QueryRow(ctx, `SELECT `+dictionaryEmpty, userID).Scan(&complete)
	})
	return complete, mapErr(err)
}
