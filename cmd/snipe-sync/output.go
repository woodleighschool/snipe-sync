package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/woodleighschool/snipe-sync/internal/app"
	"github.com/woodleighschool/snipe-sync/internal/domain"
	"github.com/woodleighschool/snipe-sync/internal/planner"
)

type reconciliationReport struct {
	app.Result
	Totals reportTotals `json:"totals"`
	Error  string       `json:"error,omitempty"`
}

type reportTotals struct {
	Users        int                         `json:"users"`
	UserActions  map[planner.UserAction]int  `json:"user_actions"`
	Assets       int                         `json:"assets"`
	AssetResults map[planner.AssetResult]int `json:"asset_results"`
	Warnings     int                         `json:"warnings"`
}

type reportFailure struct {
	cause error
}

func (e reportFailure) Error() string {
	return strings.SplitN(e.cause.Error(), "\n", 2)[0]
}

func (e reportFailure) Unwrap() error { return e.cause }

func reportResult(writer io.Writer, jsonOutput, verbose bool, result app.Result, runErr error) error {
	if err := writeReport(writer, jsonOutput, verbose, result, runErr); err != nil {
		return errors.Join(runErr, fmt.Errorf("write report: %w", err))
	}
	if runErr != nil && result.Apply != nil && result.Plan != nil {
		return reportFailure{cause: runErr}
	}
	return runErr
}

func totalsFor(plan *planner.Plan) reportTotals {
	totals := reportTotals{
		Users: len(plan.Users), UserActions: plan.UserCounts(), Assets: len(plan.Assets), AssetResults: plan.AssetCounts(),
		Warnings: len(plan.Warnings),
	}
	for _, asset := range plan.Assets {
		if asset.Warning != "" {
			totals.Warnings++
		}
	}
	return totals
}

func writeReport(writer io.Writer, jsonOutput, verbose bool, result app.Result, runErr error) error {
	if result.Plan == nil {
		return nil
	}
	report := reconciliationReport{Result: result, Totals: totalsFor(result.Plan)}
	if runErr != nil {
		report.Error = runErr.Error()
	}
	if jsonOutput {
		encoder := json.NewEncoder(writer)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(report)
	}

	style := newTextStyle(writer)
	var text strings.Builder
	for _, warning := range report.Plan.Warnings {
		fmt.Fprintf(&text, "%s %s\n", style.heading("Warning", "warning"), reportText(warning))
	}
	users := make(map[string]app.UserResult)
	assets := make(map[string]app.AssetResult)
	if report.Apply != nil {
		for _, user := range report.Apply.Users {
			users[user.Email] = user
		}
		for _, asset := range report.Apply.Assets {
			assets[asset.SerialNumber] = asset
		}
	}
	userOutcomes, assetOutcomes := map[string]int{}, map[string]int{}
	for _, user := range report.Plan.Users {
		if user.Action == planner.UserNoop && !verbose {
			continue
		}
		op := users[user.Email]
		outcome := operationResult(report.Apply != nil, &op.OperationResult)
		if user.Action != planner.UserNoop {
			userOutcomes[outcome.Status]++
		}
		writeUser(&text, style, user, outcome)
	}
	for _, asset := range report.Plan.Assets {
		if !verbose && asset.Result != planner.AssetChange && asset.Warning == "" {
			continue
		}
		op := assets[asset.SerialNumber]
		status := string(asset.Result)
		if asset.Result == planner.AssetChange {
			status = "planned"
			if report.Apply != nil {
				status = op.Status()
			}
			assetOutcomes[status]++
		}
		writeAsset(&text, style, asset, op, status, verbose, report.Apply != nil)
	}
	if text.Len() > 0 {
		text.WriteByte('\n')
	}
	writeSummary(&text, style, report, userOutcomes, assetOutcomes)
	_, err := io.WriteString(writer, text.String())
	return err
}

func writeUser(text *strings.Builder, style textStyle, user planner.UserPlan, op app.OperationResult) {
	subject := "User " + reportText(user.Email)
	action, completed := string(user.Action), ""
	switch user.Action {
	case planner.UserNoop:
		fmt.Fprintln(text, style.heading(subject, "unchanged"), "unchanged")
		return
	case planner.UserMoveDepartment:
		action, completed = "move department (absent from source)", "moved department (absent from source)"
	case planner.UserCreate:
		completed = "created"
	case planner.UserUpdate:
		completed = "updated"
	}
	switch op.Status {
	case "applied":
		action = completed
	case "planned":
	default:
		action += ": " + operationText(op)
	}
	fmt.Fprintln(text, style.heading(subject, op.Status), action)
	writeUserFields(text, style, user)
}

func writeAsset(text *strings.Builder, style textStyle, asset planner.AssetPlan, op app.AssetResult, status string, verbose, apply bool) {
	subject := "Asset " + reportText(asset.SerialNumber) + " (" + reportText(asset.Source) + ")"
	mark := status
	label := strings.ReplaceAll(status, "_", " ")
	switch status {
	case "partial":
		label = "partially applied"
	case string(planner.AssetExcluded):
		label = "skipped by policy"
	case string(planner.AssetSkipped):
		label = "skipped for missing data"
	}
	if asset.Warning != "" && asset.Result != planner.AssetChange {
		mark = "warning"
		label += " (" + reportText(asset.Warning) + ")"
	}
	fmt.Fprintln(text, style.heading(subject, mark), label)
	if verbose && asset.SkipReason != "" {
		fmt.Fprintln(text, "  "+style.label("Policy"), reportText(asset.SkipReason))
	}
	if verbose && len(asset.SkippedFields) > 0 {
		fields := make([]string, 0, len(asset.SkippedFields))
		for _, field := range asset.SkippedFields {
			fields = append(fields, string(field))
		}
		fmt.Fprintln(text, "  "+style.label("Fields skipped by policy"), strings.Join(fields, ", "))
	}
	if asset.Warning != "" && asset.Result == planner.AssetChange {
		fmt.Fprintln(text, "  "+style.marker("warning"), reportText(asset.Warning))
	}
	if asset.Note != "" {
		fmt.Fprintln(text, "  "+reportText(asset.Note))
	}
	showWrites := verbose || apply && status != "applied"
	if !asset.Patch.Empty() {
		indent := "  "
		if showWrites {
			writeOperation(text, style, "patch", operationResult(apply, op.Patch))
			indent = "    "
		}
		if asset.Patch.Name != nil {
			style.writeField(text, indent, "name", asset.CurrentName, *asset.Patch.Name)
		}
		if asset.Patch.ManagedBy != nil {
			style.writeField(text, indent, "managed_by", asset.CurrentManagedBy, *asset.Patch.ManagedBy)
		}
		if asset.Patch.StatusID != nil {
			style.writeField(text, indent, "status", asset.CurrentStatus, asset.DesiredStatus)
		}
	}
	if !showWrites {
		if asset.Checkin || asset.CheckoutUser != "" {
			style.writeField(text, "  ", "assignment", asset.CurrentAssignment, asset.CheckoutUser)
		}
		return
	}
	if asset.Checkin {
		writeOperation(text, style, "checkin", operationResult(apply, op.Checkin))
		style.writeField(text, "    ", "assignment", asset.CurrentAssignment, "")
	}
	if asset.CheckoutUser != "" {
		writeOperation(text, style, "checkout", operationResult(apply, op.Checkout))
		before := asset.CurrentAssignment
		if asset.Checkin {
			before = ""
		}
		style.writeField(text, "    ", "assignment", before, asset.CheckoutUser)
	}
}

func operationResult(apply bool, result *app.OperationResult) app.OperationResult {
	if !apply {
		return app.OperationResult{Status: "planned"}
	}
	if result == nil || result.Status == "" {
		return app.OperationResult{Status: "not_attempted"}
	}
	return *result
}

func operationText(result app.OperationResult) string {
	status := strings.ReplaceAll(result.Status, "_", " ")
	if result.Error != "" {
		status += " (" + reportText(result.Error) + ")"
	}
	return status
}

func writeOperation(text *strings.Builder, style textStyle, name string, result app.OperationResult) {
	if result.Status == "planned" {
		fmt.Fprintln(text, "  "+style.label(name))
		return
	}
	fmt.Fprintln(text, "  "+style.marker(result.Status), style.label(name), operationText(result))
}

type outcomeCount struct {
	count int
	label string
}

func outcomeLine(text *strings.Builder, label string, counts []outcomeCount) {
	var parts []string
	for _, c := range counts {
		if c.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c.count, c.label))
		}
	}
	if len(parts) > 0 {
		fmt.Fprintln(text, "  "+label, strings.Join(parts, ", "))
	}
}

func applyCounts(outcomes map[string]int) []outcomeCount {
	return []outcomeCount{
		{outcomes["applied"], "applied"}, {outcomes["partial"], "partially applied"},
		{outcomes["failed"], "failed"}, {outcomes["blocked"], "blocked"}, {outcomes["not_attempted"], "not attempted"},
	}
}

func quantity(count int, label string) string {
	if count != 1 {
		label += "s"
	}
	return fmt.Sprintf("%d %s", count, label)
}

func writeSummary(text *strings.Builder, style textStyle, report reconciliationReport, userOutcomes, assetOutcomes map[string]int) {
	t := report.Totals
	command, status := "Plan", "complete"
	users := []outcomeCount{
		{t.UserActions[planner.UserCreate], "to create"}, {t.UserActions[planner.UserUpdate], "to update"},
		{t.UserActions[planner.UserMoveDepartment], "to move department"},
	}
	assets := []outcomeCount{{t.AssetResults[planner.AssetChange], "to change"}}
	if report.Apply != nil {
		command = "Apply"
		users, assets = applyCounts(userOutcomes), applyCounts(assetOutcomes)
	}
	if report.Error != "" {
		status = "failed"
	} else if t.Warnings > 0 {
		status = "warning"
	}
	fmt.Fprintln(text, style.heading(command, status), quantity(t.Users, "user")+",", quantity(t.Assets, "asset"))
	outcomeLine(text, style.label("Users"), append(users, outcomeCount{t.UserActions[planner.UserNoop], "unchanged"}))
	outcomeLine(text, style.label("Assets"), append(assets,
		outcomeCount{t.AssetResults[planner.AssetUnchanged], "unchanged"},
		outcomeCount{t.AssetResults[planner.AssetExcluded], "skipped by policy"},
		outcomeCount{t.AssetResults[planner.AssetSkipped], "skipped for missing data"},
	))
	var issues []string
	if report.Apply != nil && len(report.Apply.Failures) > 0 {
		issues = append(issues, quantity(len(report.Apply.Failures), "failure"))
	}
	if t.Warnings > 0 {
		issues = append(issues, quantity(t.Warnings, "warning"))
	}
	if len(issues) > 0 {
		fmt.Fprintln(text, "  "+strings.Join(issues, ", "))
	}
}

func writeUserFields(text *strings.Builder, style textStyle, user planner.UserPlan) {
	current := domain.TargetUser{}
	if user.Current != nil {
		current = *user.Current
	}
	for _, field := range []struct {
		name, before string
		after        *string
	}{
		{"given_name", current.GivenName, user.Patch.GivenName},
		{"surname", current.Surname, user.Patch.Surname},
		{"username", current.Username, user.Patch.Username},
		{"email", current.Email, user.Patch.Email},
		{"start_date", current.StartDate, user.Patch.StartDate},
	} {
		if field.after != nil {
			if user.Action == planner.UserCreate {
				fmt.Fprintln(text, "  "+style.label(field.name), strconv.Quote(*field.after))
			} else {
				style.writeField(text, "  ", field.name, field.before, *field.after)
			}
		}
	}
	for _, field := range []struct {
		name   string
		before int64
		after  *int64
	}{
		{"department_id", current.DepartmentID, user.Patch.DepartmentID},
		{"location_id", current.LocationID, user.Patch.LocationID},
	} {
		if field.after != nil {
			if user.Action == planner.UserCreate {
				fmt.Fprintln(text, "  "+style.label(field.name), *field.after)
			} else {
				fmt.Fprintln(text, "  "+style.label(field.name), style.change(strconv.FormatInt(field.before, 10), strconv.FormatInt(*field.after, 10)))
			}
		}
	}
}

func (s textStyle) writeField(text *strings.Builder, indent, name, before, after string) {
	fmt.Fprintln(text, indent+s.label(name), s.change(strconv.Quote(before), strconv.Quote(after)))
}

// reportText escapes the characters in one value that could reshape a report
// or control a terminal. Printable text, including non-ASCII letters, is unchanged.
func reportText(text string) string {
	var result strings.Builder
	for _, r := range text {
		if strconv.IsPrint(r) {
			result.WriteRune(r)
		} else {
			quoted := strconv.QuoteRune(r)
			result.WriteString(quoted[1 : len(quoted)-1])
		}
	}
	return result.String()
}
