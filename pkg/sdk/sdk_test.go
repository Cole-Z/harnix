package sdk_test

import (
	"context"
	"testing"

	"github.com/Cole-Z/harnix/pkg/sdk"
)

// External package test ensures consumers can import pkg/sdk without internal/*.
func TestSDKRunMock(t *testing.T) {
	cfg := sdk.DefaultConfig()
	cfg.WorkDir = t.TempDir()
	cfg.AutoYes = true
	res, err := sdk.Run(context.Background(), "demo from external sdk_test", cfg, sdk.WithProvider(sdk.NewMockProvider()))
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit=%d status=%s err=%s", res.ExitCode, res.Status, res.LastError)
	}
	if res.RunID == "" {
		t.Fatal("missing run id")
	}
}

func TestPublicTypesCompile(t *testing.T) {
	var _ sdk.Config
	var _ sdk.Event
	var _ sdk.Result
	var _ sdk.Provider
	var _ sdk.Listener
	var _ sdk.Message
	var _ sdk.ToolSpec
	var _ sdk.StreamEvent
}
