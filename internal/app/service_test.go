package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/woodleighschool/snipe-sync/internal/config"
	"github.com/woodleighschool/snipe-sync/internal/domain"
	"github.com/woodleighschool/snipe-sync/internal/planner"
)

func TestPlanIsReadOnly(t *testing.T) {
	target := fixtureTarget()
	target.snapshot.Assets["SERIAL-1"] = domain.Asset{
		ID: 1, SerialNumber: "SERIAL-1", Name: "OLD", Manufacturer: "Example Computers",
		Status: "Ready", StatusID: 2, ManagedBy: "Primary MDM",
	}
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{
		name: "primary", devices: []domain.Device{{ID: "device-1", SerialNumber: "SERIAL-1", Name: "NEW"}},
	}}, target)

	result, err := service.Reconcile(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Plan.Assets[0].Result; got != planner.AssetChange {
		t.Fatalf("asset result = %q, want change", got)
	}
	if result.Apply != nil {
		t.Errorf("apply result = %#v, want nil", result.Apply)
	}
	if len(target.calls) != 0 {
		t.Errorf("target writes = %#v, want none", target.calls)
	}
}

func TestApplyCreatesUsersBeforeDependentCheckout(t *testing.T) {
	target := fixtureTarget()
	target.snapshot.Assets["SERIAL-1"] = domain.Asset{
		ID: 7, SerialNumber: "SERIAL-1", Name: "DEVICE", Manufacturer: "Example Computers",
		Status: "Ready", StatusID: 2, ManagedBy: "Primary MDM",
	}
	target.snapshot.Users["a@example.invalid"] = domain.TargetUser{
		ID: 9, Email: "a@example.invalid", GivenName: "Old", Username: "a",
	}
	identity := &fakeIdentity{users: []domain.User{
		{
			Present: true, GivenName: "Person", MailNickname: "person",
			UserPrincipalName: "person@example.invalid", GroupsComplete: true,
		},
		{
			Present: true, GivenName: "New", MailNickname: "a",
			UserPrincipalName: "a@example.invalid", GroupsComplete: true,
		},
	}}
	service := newTestService(t, identity, []DeviceSource{&fakeSource{
		name: "primary", devices: []domain.Device{{
			ID: "device-1", SerialNumber: "SERIAL-1", Name: "DEVICE",
			PrimaryUserPrincipalName: "person@example.invalid",
		}},
	}}, target)

	result, err := service.Reconcile(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if result.Apply == nil || result.Apply.UsersApplied != 2 || result.Apply.AssetsApplied != 1 {
		t.Fatalf("apply result = %#v", result.Apply)
	}
	want := []string{"create-user", "patch-user:9", "checkout-asset:7:user:42"}
	if !reflect.DeepEqual(target.calls, want) {
		t.Errorf("target calls = %#v, want %#v", target.calls, want)
	}
}

func TestApplyUsesGlobalAssetPhases(t *testing.T) {
	target := fixtureTarget()
	target.snapshot.Users["one@example.invalid"] = domain.TargetUser{ID: 11, Email: "one@example.invalid"}
	target.snapshot.Users["two@example.invalid"] = domain.TargetUser{ID: 12, Email: "two@example.invalid"}
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{name: "primary"}}, target)
	name := "First"
	managedBy := "Primary MDM"
	plan := planner.Plan{Assets: []planner.AssetPlan{
		{
			Result: planner.AssetChange, AssetID: 1, SerialNumber: "SERIAL-1",
			Patch: domain.AssetPatch{Name: &name}, Checkin: true, CheckoutUser: "one@example.invalid",
		},
		{
			Result: planner.AssetChange, AssetID: 2, SerialNumber: "SERIAL-2",
			Patch: domain.AssetPatch{ManagedBy: &managedBy}, Checkin: true, CheckoutUser: "two@example.invalid",
		},
	}}

	var logs bytes.Buffer
	service.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	result, err := service.apply(context.Background(), plan, target.snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if result.AssetsApplied != 2 {
		t.Fatalf("AssetsApplied = %d, want 2", result.AssetsApplied)
	}
	want := []string{
		"patch-asset:1", "patch-asset:2",
		"checkin-asset:1", "checkin-asset:2",
		"checkout-asset:1:user:11", "checkout-asset:2:user:12",
	}
	if !reflect.DeepEqual(target.calls, want) {
		t.Errorf("target calls = %#v, want %#v", target.calls, want)
	}

	completed := map[string]int{}
	decoder := json.NewDecoder(&logs)
	for decoder.More() {
		var record struct {
			Message        string `json:"msg"`
			Progress       bool
			Current, Total int
			Final          bool `json:"progress_final"`
		}
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if record.Progress && record.Final {
			completed[record.Message] = record.Current
		}
	}
	for _, phase := range []string{"Updating assets", "Checking in assets", "Checking out assets"} {
		if completed[phase] != 2 {
			t.Fatalf("%s completed: %v", phase, completed)
		}
	}
}

func TestApplySkipsAssignmentWhenCreatedUserIsUnavailable(t *testing.T) {
	target := fixtureTarget()
	target.createErr = errors.New("create failed")
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{name: "primary"}}, target)
	name := "Renamed"
	plan := planner.Plan{
		Users: []planner.UserPlan{{
			Action: planner.UserCreate, Email: "new@example.invalid",
			Patch: domain.UserPatch{Email: new("new@example.invalid")},
		}},
		Assets: []planner.AssetPlan{
			{
				Result: planner.AssetChange, AssetID: 1, SerialNumber: "SERIAL-1",
				Patch: domain.AssetPatch{Name: &name}, Checkin: true, CheckoutUser: "new@example.invalid",
			},
			{Result: planner.AssetChange, AssetID: 2, SerialNumber: "SERIAL-2", Checkin: true},
		},
	}

	result, err := service.apply(context.Background(), plan, target.snapshot)
	if err == nil {
		t.Fatal("apply error = nil, want failure")
	}
	if result.AssetsApplied != 1 || len(result.Failures) != 2 {
		t.Fatalf("apply result = %#v", result)
	}
	if got := result.Assets[0]; got.Patch.Status != "applied" || got.Checkin.Status != "blocked" || got.Checkout.Status != "blocked" {
		t.Fatalf("partial asset writes = %#v", got)
	}
	if result.Users[0].Status != "failed" {
		t.Fatalf("user outcome = %#v", result.Users[0])
	}
	want := []string{"create-user", "patch-asset:1", "checkin-asset:2"}
	if !reflect.DeepEqual(target.calls, want) {
		t.Errorf("target calls = %#v, want %#v", target.calls, want)
	}
}

func TestIncompleteSourcePreventsAllWrites(t *testing.T) {
	target := fixtureTarget()
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{
		name: "primary", err: errors.New("inventory unavailable"),
	}}, target)

	result, err := service.Reconcile(context.Background(), true)
	if err == nil {
		t.Fatal("Reconcile error = nil, want source failure")
	}
	if len(target.calls) != 0 {
		t.Errorf("target writes = %#v, want none", target.calls)
	}
	if result.Plan != nil || result.Apply != nil {
		t.Fatalf("incomplete inventory produced a result: %#v", result)
	}
}

func TestInterruptedApplyRetainsCompletedAssets(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	target := &cancellingTarget{fakeTarget: fixtureTarget(), cancel: cancel}
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{name: "primary"}}, target)
	var diagnostics bytes.Buffer
	service.logger = slog.New(slog.NewJSONHandler(&diagnostics, nil))
	name := "Updated"
	plan := planner.Plan{Assets: []planner.AssetPlan{
		{Result: planner.AssetChange, AssetID: 1, SerialNumber: "SERIAL-1", Patch: domain.AssetPatch{Name: &name}},
		{Result: planner.AssetChange, AssetID: 2, SerialNumber: "SERIAL-2", Checkin: true},
	}}
	result, err := service.apply(ctx, plan, target.snapshot)
	if !errors.Is(err, context.Canceled) || result.AssetsApplied != 1 {
		t.Fatalf("result = %#v, error = %v", result, err)
	}
	if result.Assets[0].Patch.Status != "applied" || result.Assets[1].Checkin.Status != "not_attempted" {
		t.Fatalf("interrupted outcomes = %#v", result.Assets)
	}
	if !strings.Contains(diagnostics.String(), `"current":1,"total":2`) || strings.Contains(diagnostics.String(), `"current":2,"total":2`) || !strings.Contains(diagnostics.String(), `"serial":"SERIAL-1"`) || strings.Contains(diagnostics.String(), `"serial":"SERIAL-2"`) {
		t.Fatalf("completion logs = %s", diagnostics.String())
	}
}

type cancellingTarget struct {
	*fakeTarget
	cancel context.CancelFunc
}

func (f *cancellingTarget) PatchAsset(ctx context.Context, id int64, patch domain.AssetPatch, field string) error {
	err := f.fakeTarget.PatchAsset(ctx, id, patch, field)
	f.cancel()
	return err
}

type fakeIdentity struct {
	users    []domain.User
	warnings []string
	err      error
}

func (f *fakeIdentity) ListUsers(context.Context) ([]domain.User, []string, error) {
	return f.users, f.warnings, f.err
}

type fakeSource struct {
	name    string
	devices []domain.Device
	err     error
}

func (f *fakeSource) Name() string {
	return f.name
}

func (f *fakeSource) ListDevices(context.Context) ([]domain.Device, error) {
	return f.devices, f.err
}

type fakeTarget struct {
	snapshot    *TargetSnapshot
	calls       []string
	createErr   error
	checkoutErr error
}

func fixtureTarget() *fakeTarget {
	return &fakeTarget{snapshot: &TargetSnapshot{
		Users: map[string]domain.TargetUser{}, Assets: map[string]domain.Asset{},
		Departments: map[string][]int64{"disabled": {17}}, Locations: map[string][]int64{},
		Statuses: map[string][]int64{"ready": {2}}, Manufacturers: map[string]int{"example computers": 1},
		ManagedByColumn: "_snipeit_managed_by_1",
	}}
}

func (f *fakeTarget) Snapshot(context.Context, string) (*TargetSnapshot, error) {
	return f.snapshot, nil
}

func (f *fakeTarget) CreateUser(context.Context, domain.UserPatch) (int64, error) {
	f.calls = append(f.calls, "create-user")
	return 42, f.createErr
}

func (f *fakeTarget) PatchUser(_ context.Context, userID int64, _ domain.UserPatch) error {
	f.calls = append(f.calls, "patch-user:"+strconv.FormatInt(userID, 10))
	return nil
}

func (f *fakeTarget) PatchAsset(_ context.Context, assetID int64, _ domain.AssetPatch, _ string) error {
	f.calls = append(f.calls, "patch-asset:"+strconv.FormatInt(assetID, 10))
	return nil
}

func (f *fakeTarget) CheckinAsset(_ context.Context, assetID int64) error {
	f.calls = append(f.calls, "checkin-asset:"+strconv.FormatInt(assetID, 10))
	return nil
}

func (f *fakeTarget) CheckoutAsset(_ context.Context, assetID, userID int64, _ time.Time, _ *time.Location) error {
	f.calls = append(f.calls, "checkout-asset:"+strconv.FormatInt(assetID, 10)+":user:"+strconv.FormatInt(userID, 10))
	return f.checkoutErr
}

func newTestService(t *testing.T, identity IdentitySource, sources []DeviceSource, target Target) *Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(testConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(cfg, identity, sources, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

const testConfig = `
version: 1
connections:
  microsoft:
    type: microsoft_graph
    tenant_id: tenant
    client_id: client
    client_secret: secret
  assets:
    type: snipeit
    url: https://assets.example.invalid/api/v1
    api_key: token
identity:
  name: directory
  type: entra
  connection: microsoft
  domains: [example.invalid]
devices:
  - name: primary
    type: intune
    connection: microsoft
    priority: 100
    managed_by: Primary MDM
target:
  type: snipeit
  connection: assets
  timezone: Australia/Melbourne
users:
  absent:
    department: Disabled
assets:
  manufacturers: [Example Computers]
  statuses:
    writable: [Ready]
  managed_by_field: Managed By
`

func TestCheckoutFailureRetainsSuccessfulPatchAndCheckin(t *testing.T) {
	target := fixtureTarget()
	target.snapshot.Users["person@example.invalid"] = domain.TargetUser{ID: 12}
	target.checkoutErr = errors.New("checkout rejected")
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{name: "primary"}}, target)
	plan := planner.Plan{Assets: []planner.AssetPlan{{
		Result: planner.AssetChange, AssetID: 1, SerialNumber: "SERIAL-1", Patch: domain.AssetPatch{Name: new("NEW")},
		Checkin: true, CheckoutUser: "person@example.invalid",
	}}}
	result, err := service.apply(t.Context(), plan, target.snapshot)
	if err == nil || result.AssetsApplied != 0 {
		t.Fatalf("result = %#v, error = %v", result, err)
	}
	got := result.Assets[0]
	if got.Patch.Status != "applied" || got.Checkin.Status != "applied" || got.Checkout.Status != "failed" || got.Checkout.Error != "checkout rejected" {
		t.Fatalf("outcomes = patch %v, checkin %v, checkout %v", got.Patch, got.Checkin, got.Checkout)
	}
	want := []string{"patch-asset:1", "checkin-asset:1", "checkout-asset:1:user:12"}
	if !reflect.DeepEqual(target.calls, want) {
		t.Fatalf("writes = %v, want %v", target.calls, want)
	}
}

func TestCancellationAfterPatchRetainsUnattemptedAssignment(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	target := &cancellingTarget{fakeTarget: fixtureTarget(), cancel: cancel}
	target.snapshot.Users["person@example.invalid"] = domain.TargetUser{ID: 12}
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{name: "primary"}}, target)
	plan := planner.Plan{Assets: []planner.AssetPlan{{
		Result: planner.AssetChange, AssetID: 1, SerialNumber: "SERIAL-1", Patch: domain.AssetPatch{Name: new("NEW")},
		Checkin: true, CheckoutUser: "person@example.invalid",
	}}}
	result, err := service.apply(ctx, plan, target.snapshot)
	if !errors.Is(err, context.Canceled) || result.AssetsApplied != 0 {
		t.Fatalf("result = %#v, error = %v", result, err)
	}
	got := result.Assets[0]
	if got.Patch.Status != "applied" || got.Checkin.Status != "not_attempted" || got.Checkout.Status != "not_attempted" {
		t.Fatalf("outcomes = patch %v, checkin %v, checkout %v", got.Patch, got.Checkin, got.Checkout)
	}
	if !reflect.DeepEqual(target.calls, []string{"patch-asset:1"}) {
		t.Fatalf("writes = %v", target.calls)
	}
}

func TestCancelledApplyLeavesAllUsersUnattempted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	target := fixtureTarget()
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{name: "primary"}}, target)
	plan := planner.Plan{Users: []planner.UserPlan{{Action: planner.UserCreate, Email: "new@example.invalid"}, {Action: planner.UserUpdate, Email: "existing@example.invalid"}}}
	result, err := service.apply(ctx, plan, target.snapshot)
	if !errors.Is(err, context.Canceled) || len(target.calls) != 0 {
		t.Fatalf("error = %v; writes = %v", err, target.calls)
	}
	for _, user := range result.Users {
		if user.Status != "not_attempted" {
			t.Fatalf("unattempted user = %#v", user)
		}
	}
}

func TestPlanningFailureRetainsEnrichmentWarning(t *testing.T) {
	target := fixtureTarget()
	target.snapshot.Departments = nil
	service := newTestService(t, &fakeIdentity{warnings: []string{"Group enrichment unavailable"}}, []DeviceSource{&fakeSource{name: "primary"}}, target)
	var logs bytes.Buffer
	service.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	result, err := service.Reconcile(t.Context(), false)
	if err == nil || result.Plan != nil {
		t.Fatalf("result = %#v, error = %v", result, err)
	}
	if strings.Count(logs.String(), "Group enrichment unavailable") != 1 {
		t.Fatalf("enrichment warning lost: %s", &logs)
	}
}

func TestBlankSerialPreventsAbsenceWrites(t *testing.T) {
	target := fixtureTarget()
	target.snapshot.Users["missing@example.invalid"] = domain.TargetUser{ID: 7, DepartmentID: 5}
	target.snapshot.Assets["SERIAL"] = domain.Asset{
		ID: 42, SerialNumber: "SERIAL", Manufacturer: "Example Computers", Status: "Ready", StatusID: 2,
		ManagedBy: "Primary MDM", AssignedToType: "user", AssignedToID: 7,
	}
	service := newTestService(t, &fakeIdentity{}, []DeviceSource{&fakeSource{
		name: "primary", devices: []domain.Device{{ID: "unidentified", SerialNumber: " \t"}},
	}}, target)
	service.config.Assets.Absent.Enabled = true
	result, err := service.Reconcile(t.Context(), true)
	if err == nil || !strings.Contains(err.Error(), "serial") || result.Plan != nil || len(target.calls) != 0 {
		t.Fatalf("incomplete inventory: err %v, target calls %v", err, target.calls)
	}
}
