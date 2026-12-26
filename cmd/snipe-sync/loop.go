package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/woodleighschool/snipe-sync/internal/app"
	"github.com/woodleighschool/snipe-sync/internal/planner"
)

type reconciler interface {
	Reconcile(context.Context, bool) (app.Result, error)
}

func runLoop(ctx context.Context, interval time.Duration, service reconciler, logger *slog.Logger) {
	for ctx.Err() == nil {
		_ = runCycle(ctx, service, logger)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

func runCycle(ctx context.Context, service reconciler, logger *slog.Logger) error {
	started := time.Now()
	result, err := service.Reconcile(ctx, true)
	if ctx.Err() != nil && result.Plan == nil {
		return err
	}
	attributes := []any{"duration", time.Since(started)}
	level := slog.LevelDebug
	if plan := result.Plan; plan != nil {
		logEvaluations(ctx, logger, plan)
		t := totalsFor(plan)
		attributes = append(attributes, "users", t.Users, "user_actions", t.UserActions,
			"assets", t.Assets, "asset_results", t.AssetResults, "warnings", t.Warnings)
		if t.Warnings > 0 {
			level = slog.LevelInfo
		}
	}
	if applied := result.Apply; applied != nil {
		partial := 0
		for _, asset := range applied.Assets {
			if asset.Status() == "partial" {
				partial++
				logger.WarnContext(ctx, "asset partially applied", "serial", asset.SerialNumber,
					"patch", asset.Patch, "checkin", asset.Checkin, "checkout", asset.Checkout)
			}
		}
		attributes = append(attributes, "users_applied", applied.UsersApplied,
			"assets_applied", applied.AssetsApplied, "assets_partially_applied", partial, "errors", len(applied.Failures))
		if applied.UsersApplied+applied.AssetsApplied+partial > 0 {
			level = slog.LevelInfo
		}
	}
	switch {
	case ctx.Err() != nil:
		logger.InfoContext(ctx, "reconciliation interrupted", attributes...)
	case err != nil:
		logger.ErrorContext(ctx, "reconciliation failed", append(attributes, "error", err)...)
	default:
		logger.Log(ctx, level, "reconciliation complete", attributes...)
	}
	return err
}

func logEvaluations(ctx context.Context, logger *slog.Logger, plan *planner.Plan) {
	for _, user := range plan.Users {
		if user.Action == planner.UserNoop {
			logger.DebugContext(ctx, "user evaluated", "email", user.Email, "action", user.Action)
		}
	}
	for _, asset := range plan.Assets {
		if asset.Warning != "" {
			logger.WarnContext(ctx, "asset needs attention", "source", asset.Source, "serial", asset.SerialNumber, "warning", asset.Warning)
		}
		if asset.Result != planner.AssetChange || len(asset.SkippedFields) > 0 {
			logger.DebugContext(ctx, "asset evaluated", "source", asset.Source, "serial", asset.SerialNumber,
				"result", asset.Result, "skip_reason", asset.SkipReason, "skipped_fields", asset.SkippedFields, "note", asset.Note)
		}
	}
}
