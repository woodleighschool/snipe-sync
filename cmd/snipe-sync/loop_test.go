package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/woodleighschool/snipe-sync/internal/app"
	"github.com/woodleighschool/snipe-sync/internal/planner"
)

func TestRunLoopCancelsInFlightReconciliation(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	service := blockingReconciler{started: started}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo}))
	go func() {
		runLoop(ctx, time.Hour, service, logger)
		close(done)
	}()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("runLoop did not stop after cancellation")
	}
	if strings.Contains(output.String(), "reconciliation failed") {
		t.Errorf("shutdown logged a reconciliation failure: %s", output.String())
	}
}

func TestRunCycleReportsMaterialChangesAndKeepsPolicyDetailsAtDebug(t *testing.T) {
	plan := outputFixture()
	service := staticReconciler{result: app.Result{Plan: &plan, Apply: &app.ApplyResult{UsersApplied: 1, AssetsApplied: 1}}}
	for _, level := range []slog.Level{slog.LevelInfo, slog.LevelDebug} {
		var output bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: level}))
		if err := runCycle(t.Context(), service, logger); err != nil {
			t.Fatal(err)
		}
		var summary, policy, missing bool
		for _, record := range decodeLogRecords(t, output.Bytes()) {
			switch record.Message {
			case "reconciliation complete":
				summary = record.Level == "INFO" && record.AssetResults[planner.AssetExcluded] == 1 && record.AssetsApplied == 1
			case "asset evaluated":
				if record.Serial == "SERIAL-3" {
					policy = true
				}
			case "asset needs attention":
				if record.Serial == "SERIAL-2" && record.Level == "WARN" {
					missing = true
				}
			}
		}
		if !summary || !missing || policy != (level == slog.LevelDebug) {
			t.Errorf("%s logs: %s", level, &output)
		}
	}
	plan = planner.Plan{Assets: []planner.AssetPlan{plan.Assets[2]}}
	service.result.Apply = &app.ApplyResult{}
	var quiet bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&quiet, nil))
	if err := runCycle(t.Context(), service, logger); err != nil || quiet.Len() != 0 {
		t.Fatalf("policy-only cycle: %s, %v", &quiet, err)
	}
}

func TestInterruptedCycleRetainsPartialAssetWithoutCountingItAsApplied(t *testing.T) {
	plan := outputFixture()
	asset := app.AssetResult{
		SerialNumber: "SERIAL-1", Patch: &app.OperationResult{Status: "applied"},
		Checkin: &app.OperationResult{Status: "not_attempted"}, Checkout: &app.OperationResult{Status: "not_attempted"},
	}
	service := staticReconciler{result: app.Result{Plan: &plan, Apply: &app.ApplyResult{Assets: []app.AssetResult{asset}}}, err: context.Canceled}
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := runCycle(ctx, service, logger); !errors.Is(err, context.Canceled) {
		t.Fatalf("runCycle error = %v, want context cancellation", err)
	}
	var partial, summary bool
	for _, record := range decodeLogRecords(t, output.Bytes()) {
		switch record.Message {
		case "asset partially applied":
			partial = record.Serial == "SERIAL-1" && record.Patch.Status == "applied" && record.Checkout.Status == "not_attempted"
		case "reconciliation interrupted":
			summary = record.AssetsApplied == 0 && record.AssetsPartial == 1
		}
	}
	if !partial || !summary {
		t.Fatalf("interrupted cycle: %s", &output)
	}
}

type blockingReconciler struct {
	started chan<- struct{}
}

func (r blockingReconciler) Reconcile(ctx context.Context, _ bool) (app.Result, error) {
	close(r.started)
	<-ctx.Done()
	return app.Result{}, ctx.Err()
}

type staticReconciler struct {
	result app.Result
	err    error
}

func (r staticReconciler) Reconcile(context.Context, bool) (app.Result, error) {
	return r.result, r.err
}

type logRecord struct {
	AssetsPartial   int `json:"assets_partially_applied"`
	Patch, Checkout app.OperationResult
	Level           string                      `json:"level"`
	Message         string                      `json:"msg"`
	Serial          string                      `json:"serial"`
	AssetResults    map[planner.AssetResult]int `json:"asset_results"`
	AssetsApplied   int                         `json:"assets_applied"`
}

func decodeLogRecords(t *testing.T, data []byte) []logRecord {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	var records []logRecord
	for {
		var record logRecord
		if err := decoder.Decode(&record); err != nil {
			if errors.Is(err, io.EOF) {
				return records
			}
			t.Fatalf("decode log: %v", err)
		}
		records = append(records, record)
	}
}
