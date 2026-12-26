// Package app composes providers around the deterministic reconciliation planner.
package app

import (
	"context"
	"time"

	"github.com/woodleighschool/snipe-sync/internal/domain"
	"github.com/woodleighschool/snipe-sync/internal/planner"
)

// DeviceSource provides one complete named managed-device snapshot.
type DeviceSource interface {
	Name() string
	ListDevices(context.Context) ([]domain.Device, error)
}

// IdentitySource provides one complete directory snapshot plus non-fatal enrichment warnings.
type IdentitySource interface {
	ListUsers(context.Context) ([]domain.User, []string, error)
}

// TargetSnapshot is the complete target state and metadata needed by the planner.
type TargetSnapshot struct {
	Users           map[string]domain.TargetUser
	Assets          map[string]domain.Asset
	Departments     map[string][]int64
	Locations       map[string][]int64
	Statuses        map[string][]int64
	Manufacturers   map[string]int
	ManagedByColumn string
}

// Target provides the Snipe snapshot and ordered mutation primitives.
type Target interface {
	Snapshot(context.Context, string) (*TargetSnapshot, error)
	CreateUser(context.Context, domain.UserPatch) (int64, error)
	PatchUser(context.Context, int64, domain.UserPatch) error
	PatchAsset(context.Context, int64, domain.AssetPatch, string) error
	CheckinAsset(context.Context, int64) error
	CheckoutAsset(context.Context, int64, int64, time.Time, *time.Location) error
}

// Failure identifies one independent mutation that could not be completed.
type Failure struct {
	Kind       string `json:"kind"`
	Identifier string `json:"identifier"`
	Error      string `json:"error"`
}

// ApplyResult summarizes writes attempted from one immutable plan.
type ApplyResult struct {
	UsersApplied  int           `json:"users_applied"`
	AssetsApplied int           `json:"assets_applied"`
	Failures      []Failure     `json:"failures,omitempty"`
	Users         []UserResult  `json:"users"`
	Assets        []AssetResult `json:"assets"`
}

// OperationResult records an API outcome, without implying a subsequent readback.
// Unattempted operations have not started; blocked operations have a failed prerequisite.
type OperationResult struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// UserResult records the create or patch request for one user.
type UserResult struct {
	Email     string `json:"email"`
	Operation string `json:"operation"`
	OperationResult
}

// AssetResult retains each requested write, including successful partial changes.
type AssetResult struct {
	SerialNumber string           `json:"serial_number"`
	Patch        *OperationResult `json:"patch,omitempty"`
	Checkin      *OperationResult `json:"checkin,omitempty"`
	Checkout     *OperationResult `json:"checkout,omitempty"`
}

// Status summarizes only the requested writes. A later failure or interruption
// leaves an earlier successful write visible as a partial outcome.
func (r AssetResult) Status() string {
	applied, incomplete := false, false
	status := "not_attempted"
	for _, operation := range []*OperationResult{r.Patch, r.Checkin, r.Checkout} {
		if operation == nil {
			continue
		}
		switch operation.Status {
		case "applied":
			applied = true
			continue
		case "failed":
			status = "failed"
		case "blocked":
			if status != "failed" {
				status = "blocked"
			}
		}
		incomplete = true
	}
	if applied {
		if incomplete {
			return "partial"
		}
		return "applied"
	}
	return status
}

// Result combines a complete plan with the outcome of applying it.
type Result struct {
	Plan  *planner.Plan `json:"plan,omitempty"`
	Apply *ApplyResult  `json:"apply,omitempty"`
}
