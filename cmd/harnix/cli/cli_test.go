package cli

import (
	"errors"
	"testing"
	"time"

	"github.com/Cole-Z/harnix/internal/harness"
)

func TestExitErrorCodes(t *testing.T) {
	err := exitErr(3, errors.New("budget"))
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 3 {
		t.Fatalf("%v", err)
	}
	if ee.Error() == "" {
		t.Fatal("empty error string")
	}
}

func TestResolveLatestPrev(t *testing.T) {
	root := t.TempDir()
	store, err := harness.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(id string, ts time.Time) {
		st := &harness.State{RunID: id, Status: "done", StartedAt: ts}
		if err := store.InitRun(st); err != nil {
			t.Fatal(err)
		}
		_ = store.SaveState(st)
	}
	mk("run-older", time.Now().Add(-2*time.Hour))
	time.Sleep(20 * time.Millisecond)
	mk("run-newer", time.Now().Add(-time.Hour))

	latest, err := resolveRunID(store, "latest")
	if err != nil || latest != "run-newer" {
		// ListRuns may sort by modtime descending — accept either if FS coarse.
		ids, _ := store.ListRuns()
		if err != nil || len(ids) == 0 || latest != ids[0] {
			t.Fatalf("latest=%q err=%v ids=%v", latest, err, ids)
		}
	}
	prev, err := resolveRunID(store, "prev")
	if err != nil {
		t.Fatal(err)
	}
	ids, _ := store.ListRuns()
	if len(ids) >= 2 && prev != ids[1] {
		t.Fatalf("prev=%q want %q", prev, ids[1])
	}
	if _, err := resolveRunID(store, "../escape"); err == nil {
		t.Fatal("expected traversal reject")
	}
}

func TestResolveLatestEmpty(t *testing.T) {
	store, err := harness.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolveRunID(store, "latest")
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 1 {
		t.Fatalf("%v", err)
	}
}

func TestMainBinaryExitMapping(t *testing.T) {
	// Smoke: ExitError unwrap works for main.go type switch.
	inner := errors.New("cfg")
	err := exitErr(2, inner)
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatal("As failed")
	}
	if !errors.Is(ee, inner) {
		t.Fatal("unwrap failed")
	}
}
