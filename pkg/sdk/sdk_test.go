package sdk

import (
	"context"
	"testing"

	"github.com/Cole-Z/harnix/internal/config"
)

func TestSDKRunMock(t *testing.T) {
	cfg := config.Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	cfg.Budgets.MaxSteps = 8
	res, err := Run(context.Background(), "demo from sdk", Options{
		WorkDir:  t.TempDir(),
		Config:   cfg,
		Provider: NewMockProvider(),
		Model:    "mock-demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit=%d status=%s err=%s", res.ExitCode, res.State.Status, res.State.LastError)
	}
	if res.State.RunID == "" {
		t.Fatal("missing run id")
	}
}
