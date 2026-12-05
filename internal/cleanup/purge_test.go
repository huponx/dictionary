package cleanup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/huponx/dictionary/internal/filestore"
	"github.com/huponx/dictionary/internal/store"
	"github.com/huponx/gocommon/identityclient"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Needs the schema of db-migration; set DICTIONARY_TEST_POSTGRES_URL (see internal/store).
func TestPurgeDeleted(t *testing.T) {
	url := os.Getenv("DICTIONARY_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("DICTIONARY_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	st, err := store.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	user, other := uuid.NewString(), uuid.NewString()
	for _, u := range []string{user, other} {
		if _, err := pool.Exec(ctx, `INSERT INTO dictionary_saved_words (user_id, grp, word) SELECT $1, 'en', 'w' || g FROM generate_series(1, 7) g`, u); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO dictionary_review_bonus (user_id, expires_at) VALUES ($1, now() + interval '1 day')`, u); err != nil {
			t.Fatal(err)
		}
	}
	defer pool.Exec(context.Background(), `DELETE FROM dictionary_saved_words WHERE user_id = ANY($1)`, []string{user, other})  //nolint:errcheck
	defer pool.Exec(context.Background(), `DELETE FROM dictionary_review_bonus WHERE user_id = ANY($1)`, []string{user, other}) //nolint:errcheck

	root := t.TempDir()
	stores := map[string]*filestore.Store{}
	for _, k := range []string{"images", "audio", "exports"} {
		stores[k] = &filestore.Store{Dir: filepath.Join(root, k)}
		for _, u := range []string{user, other} {
			if err := stores[k].Write(u, uuid.NewString(), "png", []byte("x")); err != nil {
				t.Fatal(err)
			}
		}
	}
	purger := identityclient.NewFakePurger()
	purger.Delete(user, time.Now().Add(-time.Minute))

	c := &Cleaner{Store: st, Files: stores["images"], Audio: stores["audio"], Exports: stores["exports"], Log: zap.NewNop(),
		Purger: purger, Config: Config{PurgeBatch: 2}}
	count := func(q, id string) (n int) {
		if err := pool.QueryRow(ctx, q, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// the data goes at once and identity is told
	c.PurgeDeleted(ctx)
	if n := count(`SELECT count(*) FROM dictionary_saved_words WHERE user_id = $1`, user); n != 0 {
		t.Errorf("%d words left", n)
	}
	if n := count(`SELECT count(*) FROM dictionary_review_bonus WHERE user_id = $1`, user); n != 0 {
		t.Errorf("review bonus left")
	}
	for k, s := range stores {
		if _, err := os.Stat(filepath.Join(s.Dir, user)); !os.IsNotExist(err) {
			t.Errorf("%s: files of the deleted user left (%v)", k, err)
		}
		if _, err := os.Stat(filepath.Join(s.Dir, other)); err != nil {
			t.Errorf("%s: files of another user: %v", k, err)
		}
	}
	if !purger.Marked("dictionary", user) {
		t.Fatal("identity was not told the data is purged")
	}
	if !purger.Finished(user) {
		t.Error("FinishDelete was not asked after the mark")
	}
	// a live user is untouched
	if n := count(`SELECT count(*) FROM dictionary_saved_words WHERE user_id = $1`, other); n != 7 {
		t.Errorf("a live user has %d words", n)
	}
}

// A save that slips in after the batches (it passed the live check just before the delete) must not be missed: the user
// is not marked purged, stays on the list of identity, and the next tick purges the new row too.
func TestPurgeDeletedLateWriteIsPurgedOnTheNextTick(t *testing.T) {
	url := os.Getenv("DICTIONARY_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("DICTIONARY_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	st, err := store.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	user := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO dictionary_saved_words (user_id, grp, word) VALUES ($1, 'en', 'first')`, user); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(context.Background(), `DELETE FROM dictionary_saved_words WHERE user_id = $1`, user) //nolint:errcheck
	purger := identityclient.NewFakePurger()
	purger.Delete(user, time.Now().Add(-time.Minute))
	c := &Cleaner{Store: st, Log: zap.NewNop(), Purger: purger, Config: Config{PurgeBatch: 10}}
	c.beforeComplete = func(ctx context.Context, id string) {
		if _, err := pool.Exec(ctx, `INSERT INTO dictionary_saved_words (user_id, grp, word) VALUES ($1, 'en', 'late')`, id); err != nil {
			t.Error(err)
		}
	}
	words := func() (n int) {
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM dictionary_saved_words WHERE user_id = $1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	c.PurgeDeleted(ctx)
	if purger.Marked("dictionary", user) {
		t.Fatal("marked purged while a late row was there")
	}
	if words() != 1 {
		t.Fatalf("the late row is missing (%d words)", words())
	}

	c.beforeComplete = nil
	c.PurgeDeleted(ctx)
	if words() != 0 {
		t.Errorf("%d words left after the second tick", words())
	}
	if !purger.Marked("dictionary", user) {
		t.Error("not marked purged after the second tick")
	}
}
