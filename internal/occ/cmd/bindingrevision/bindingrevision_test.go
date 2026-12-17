// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package bindingrevision

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/api/gen"
)

func ptr[T any](v T) *T { return &v }

// --- table ---

func TestPrintTable(t *testing.T) {
	now := time.Now().Add(-2 * time.Hour)
	var out bytes.Buffer
	require.NoError(t, PrintTable(&out, []Row{
		{Name: "api-ccc-r3", Cause: "Override", Health: "Progressing", Active: true, CreatedAt: &now},
		{Name: "api-bbb-r2", Cause: "Deploy", Health: "Healthy", KnownGood: true, CreatedAt: &now},
	}))

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 3)
	assert.Equal(t, []string{"NAME", "CAUSE", "HEALTH", "ACTIVE", "KNOWN-GOOD", "AGE", "MESSAGE"}, strings.Fields(lines[0]))
	assert.Equal(t, []string{"api-ccc-r3", "Override", "Progressing", "true", "false", "2h"}, strings.Fields(lines[1]))
	assert.Equal(t, []string{"api-bbb-r2", "Deploy", "Healthy", "false", "true", "2h"}, strings.Fields(lines[2]))
}

func TestPrintActivations(t *testing.T) {
	recent, older := time.Now().Add(-2*time.Minute), time.Now().Add(-3*time.Hour)
	var out bytes.Buffer
	require.NoError(t, PrintActivations(&out, "revtest", &gen.BindingRevisionStatus{
		Activations: &[]gen.RevisionActivation{
			{ActivatedAt: recent, BindingGeneration: 13, ReplacedRevision: ptr[int64](5),
				Message: ptr("r5 broke \u202elogin\nsee #42")},
			{ActivatedAt: older, BindingGeneration: 9},
		},
	}))

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 4, out.String())
	assert.Equal(t, "Activations:", lines[0])
	assert.Equal(t, []string{"AGE", "GENERATION", "REPLACED", "MESSAGE"}, strings.Fields(lines[1]))
	// The message is shown on one line with format characters escaped, as in
	// the revision table.
	assert.Equal(t, []string{"2m", "13", "revtest-r5", "r5", "broke", `\u202elogin`, "see", "#42"},
		strings.Fields(lines[2]))
	// The first activation of a binding replaced nothing and may carry no message.
	assert.Equal(t, []string{"3h", "9", "-"}, strings.Fields(lines[3]))
}

func TestPrintActivations_NoneRecorded(t *testing.T) {
	for name, status := range map[string]*gen.BindingRevisionStatus{
		"no status": nil, "unset": {}, "empty": {Activations: &[]gen.RevisionActivation{}},
	} {
		var out bytes.Buffer
		require.NoError(t, PrintActivations(&out, "revtest", status), name)
		assert.Empty(t, out.String(), name)
	}
}

func TestPrintTable_Empty(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, PrintTable(&out, nil))
	assert.Equal(t, "No revisions found\n", out.String())
}

func TestStatusRow(t *testing.T) {
	health := gen.BindingRevisionStatusHealth("Degraded")
	row := StatusRow(Row{Name: "api-r1"}, &gen.BindingRevisionStatus{Health: &health, Active: ptr(true), KnownGood: ptr(true)})
	assert.Equal(t, Row{Name: "api-r1", Health: "Degraded", Active: true, KnownGood: true}, row)
	assert.Equal(t, Row{Name: "api-r1"}, StatusRow(Row{Name: "api-r1"}, nil), "a revision with no status yet")
}

func TestValidateOutput(t *testing.T) {
	assert.NoError(t, ValidateOutput("table"))
	assert.NoError(t, ValidateOutput("yaml"))
	assert.ErrorContains(t, ValidateOutput("json"), `unsupported output format "json"`)
}

func TestFormatValue(t *testing.T) {
	tests := []struct {
		in   any
		want string
	}{
		{in: nil, want: "(unset)"},
		{in: "api-aaa", want: `"api-aaa"`},
		{in: map[string]any{"replicas": float64(3)}, want: `{"replicas":3}`},
		{in: true, want: "true"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, formatValue(tt.in))
	}
}

func TestConfirm(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"y\n", true}, {"YES\n", true}, {"n\n", false}, {"\n", false}, {"", false}, {"maybe\n", false},
	}
	for _, tt := range tests {
		var out bytes.Buffer
		got, err := confirm(strings.NewReader(tt.input), &out, "Proceed?")
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "input %q", tt.input)
		assert.Equal(t, "Proceed? [y/N]: ", out.String())
	}
}

// --- rollback flow ---

// fakeAPI records the rollback calls it receives.
type fakeAPI struct {
	calls    []bool   // the dryRun flag of each call
	targets  []*int64 // the revision each call named; nil asks for the previous one
	expected []int64  // the binding generation each call was limited to; 0 for none
	preview  *gen.RollbackResponse
	result   *gen.RollbackResponse
	err      error
}

func (f *fakeAPI) rollback(_ context.Context, revision *int64, dryRun bool,
	expected int64) (*gen.RollbackResponse, error) {
	f.calls = append(f.calls, dryRun)
	f.targets = append(f.targets, revision)
	f.expected = append(f.expected, expected)
	if f.err != nil {
		return nil, f.err
	}
	if dryRun {
		return f.preview, nil
	}
	return f.result, nil
}

// testKind and testBindingName name the binding the rollback and delete flows
// run against.
const (
	testKind        = "release binding"
	testBindingName = "api-dev"
)

func newFakeAPI() *fakeAPI {
	warnings := []gen.RollbackWarning{{Code: gen.TargetNotKnownGood, Message: "revision 1 never stayed Healthy for the known-good window"}}
	changes := []gen.RollbackSpecChange{{Field: "releaseName", Current: "api-ccc", Target: "api-aaa"}}
	resp := func(dryRun bool) *gen.RollbackResponse {
		return &gen.RollbackResponse{RevisionName: "api-dev-r1", Revision: 1, TargetRevision: 1, RevertedFrom: ptr(int64(3)),
			BindingGeneration: ptr(int64(12)), DryRun: dryRun, Changes: changes, Warnings: warnings}
	}
	return &fakeAPI{preview: resp(true), result: resp(false)}
}

func answer(yes bool, err error) (Confirmer, *int) {
	asked := 0
	return func(io.Writer, string) (bool, error) {
		asked++
		return yes, err
	}, &asked
}

func run(t *testing.T, api *fakeAPI, opts RollbackOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	opts.Kind, opts.Binding, opts.Out = testKind, testBindingName, &out
	if opts.Revision == 0 {
		opts.Revision = 1
	}
	err := RunRollback(context.Background(), opts, api.rollback)
	return out.String(), err
}

func TestRunRollback_DryRunPreviewsOnly(t *testing.T) {
	api := newFakeAPI()
	confirmer, asked := answer(true, nil)

	out, err := run(t, api, RollbackOptions{DryRun: true, Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, api.calls, "only the dry-run call")
	assert.Zero(t, *asked, "no prompt for a dry run")
	assert.Contains(t, out, `Rolling back release binding "api-dev" from revision 3 to revision 1.`)
	assert.Contains(t, out, "No revision is created: api-dev-r1 becomes active again.")
	assert.Contains(t, out, `releaseName: "api-ccc" -> "api-aaa"`)
	assert.Contains(t, out, "! TargetNotKnownGood: revision 1 never stayed Healthy for the known-good window")
	assert.Contains(t, out, "Dry run: nothing was changed.")
}

func TestRunRollback_ConfirmedApplies(t *testing.T) {
	api := newFakeAPI()
	confirmer, asked := answer(true, nil)

	out, err := run(t, api, RollbackOptions{Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{true, true, false}, api.calls, "preview, the check after the confirmation, then apply")
	assert.Equal(t, 1, *asked)
	assert.Equal(t, 1, strings.Count(out, "! TargetNotKnownGood"), "warnings are shown once, before the prompt")
	assert.Contains(t, out, `Rolled back release binding "api-dev" to revision 1: api-dev-r1 is active again.`)
}

func TestRunRollback_DeclinedChangesNothing(t *testing.T) {
	api := newFakeAPI()
	confirmer, _ := answer(false, nil)

	out, err := run(t, api, RollbackOptions{Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, api.calls, "no apply call after a no")
	assert.Contains(t, out, "Rollback cancelled.")
}

func TestRunRollback_YesSkipsPromptAndPrintsWarnings(t *testing.T) {
	api := newFakeAPI()
	confirmer, asked := answer(false, nil)

	out, err := run(t, api, RollbackOptions{Yes: true, Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{false}, api.calls, "applied directly")
	assert.Zero(t, *asked)
	assert.Contains(t, out, "! TargetNotKnownGood")
	assert.Contains(t, out, "api-dev-r1 is active again")
}

func TestRunRollback_NoTerminalWithoutYesIsAnError(t *testing.T) {
	api := newFakeAPI()
	confirmer, _ := answer(false, errors.New("stdin is not a terminal; pass --yes to proceed without confirmation"))

	_, err := run(t, api, RollbackOptions{Confirm: confirmer})
	require.ErrorContains(t, err, "pass --yes")
	assert.Equal(t, []bool{true}, api.calls, "nothing applied")
}

func TestRunRollback_PreviewErrorStops(t *testing.T) {
	api := newFakeAPI()
	api.err = errors.New(`ComponentRelease "api-aaa" bound by revision 1 has been deleted`)
	confirmer, asked := answer(true, nil)

	_, err := run(t, api, RollbackOptions{Confirm: confirmer})
	require.ErrorContains(t, err, "has been deleted")
	assert.Zero(t, *asked)
}

func TestRunRollback_NoSpecChange(t *testing.T) {
	api := newFakeAPI()
	noChange := []gen.RollbackWarning{{Code: gen.NoSpecChange, Message: "revision 3 records the current spec"}}
	api.preview.Warnings, api.result.Warnings = noChange, noChange
	api.preview.Changes = nil
	for _, r := range []*gen.RollbackResponse{api.preview, api.result} {
		r.Revision, r.TargetRevision, r.RevisionName = 3, 3, "api-dev-r3"
	}
	confirmer, _ := answer(true, nil)

	out, err := run(t, api, RollbackOptions{Revision: 3, Confirm: confirmer})
	require.NoError(t, err)
	assert.Contains(t, out, "The binding's spec already matches that revision, so the rollback changes no spec.")
	assert.Contains(t, out, `The spec of release binding "api-dev" already matches revision 3 (api-dev-r3); no spec changed.`)
	assert.NotContains(t, out, "Changes:")
}

func TestRunRollback_ShowsDisplayName(t *testing.T) {
	api := newFakeAPI()
	display := "api-aaa-r1"
	api.preview.RevisionDisplayName, api.result.RevisionDisplayName = &display, &display
	confirmer, _ := answer(true, nil)

	out, err := run(t, api, RollbackOptions{Confirm: confirmer})
	require.NoError(t, err)
	assert.Contains(t, out, "No revision is created: api-aaa-r1 becomes active again.")
	assert.Contains(t, out, `Rolled back release binding "api-dev" to revision 1: api-aaa-r1 is active again.`)
}

func TestDisplayName(t *testing.T) {
	assert.Equal(t, "frontend-r1", DisplayName("frontend", 1))
}

func TestRunRollback_NegativeRevisionRejected(t *testing.T) {
	api := newFakeAPI()
	err := RunRollback(context.Background(), RollbackOptions{Revision: -1, Out: io.Discard}, api.rollback)
	require.ErrorContains(t, err, "--revision must be at least 1")
	assert.Empty(t, api.calls)
}

// runImplicit runs RunRollback without a revision.
func runImplicit(t *testing.T, api *fakeAPI, opts RollbackOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	opts.Kind, opts.Binding, opts.Out = testKind, testBindingName, &out
	err := RunRollback(context.Background(), opts, api.rollback)
	return out.String(), err
}

func TestRunRollback_ImplicitPreviewsThenAppliesTheConfirmedTarget(t *testing.T) {
	api := newFakeAPI()
	confirmer, asked := answer(true, nil)
	out, err := runImplicit(t, api, RollbackOptions{Confirm: confirmer})
	require.NoError(t, err)

	assert.Equal(t, []bool{true, true, false}, api.calls)
	require.Len(t, api.targets, 3)
	assert.Nil(t, api.targets[0], "the preview asks the server for the previous revision")
	require.NotNil(t, api.targets[1])
	assert.Equal(t, int64(1), *api.targets[1], "the check after the confirmation names the previewed target")
	require.NotNil(t, api.targets[2])
	assert.Equal(t, int64(1), *api.targets[2], "the rollback is applied to the previewed target by number")
	assert.Equal(t, 1, *asked)
	assert.Contains(t, out, `Rolling back release binding "api-dev" from revision 3 to revision 1.`)
	assert.Contains(t, out, "Target: api-dev-r1, the revision active before the current one (no --revision given).")
	assert.Contains(t, out, `Rolled back release binding "api-dev" to revision 1`)
}

func TestRunRollback_ImplicitDeclinedChangesNothing(t *testing.T) {
	api := newFakeAPI()
	confirmer, _ := answer(false, nil)
	out, err := runImplicit(t, api, RollbackOptions{Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, api.calls)
	assert.Contains(t, out, "Rollback cancelled.")
}

func TestRunRollback_ImplicitDryRun(t *testing.T) {
	api := newFakeAPI()
	out, err := runImplicit(t, api, RollbackOptions{DryRun: true})
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, api.calls)
	assert.Nil(t, api.targets[0])
	assert.Contains(t, out, "the revision active before the current one")
	assert.Contains(t, out, "Dry run: nothing was changed.")
}

func TestRunRollback_ImplicitWithYesIsOneServerDecision(t *testing.T) {
	api := newFakeAPI()
	confirmer, asked := answer(false, nil)
	out, err := runImplicit(t, api, RollbackOptions{Yes: true, Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{false}, api.calls)
	assert.Nil(t, api.targets[0], "the server resolves and applies the previous revision in one request")
	assert.Equal(t, 0, *asked)
	assert.Contains(t, out, "Rolling back to revision 1, the previously active revision.")
}

func TestRunRollback_ImplicitWithoutPreviousRevisionFails(t *testing.T) {
	api := newFakeAPI()
	api.err = errors.New("No previous revision to roll back to: the previously active revision has been deleted")
	confirmer, asked := answer(true, nil)
	out, err := runImplicit(t, api, RollbackOptions{Confirm: confirmer})
	require.ErrorContains(t, err, "No previous revision to roll back to")
	assert.Equal(t, 0, *asked, "nothing is offered")
	assert.Equal(t, []bool{true}, api.calls)
	assert.NotContains(t, out, "Rolled back")
}

func TestRunRollback_ImplicitWithoutTerminalNeedsYes(t *testing.T) {
	api := newFakeAPI()
	confirmer, _ := answer(false, errors.New("stdin is not a terminal; pass --yes to proceed without confirmation"))
	_, err := runImplicit(t, api, RollbackOptions{Confirm: confirmer})
	require.ErrorContains(t, err, "pass --yes")
	assert.Equal(t, []bool{true}, api.calls, "nothing is applied")
}

// The confirmed rollback is applied only to the binding state the user saw:
// it carries the generation the preview returned, so a deploy that lands even
// after the second preview is refused by the server instead of overwritten.
func TestRunRollback_AppliesOnlyToThePreviewedGeneration(t *testing.T) {
	api := newFakeAPI()
	confirmer, _ := answer(true, nil)
	_, err := runImplicit(t, api, RollbackOptions{Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{true, true, false}, api.calls)
	assert.Equal(t, []int64{0, 0, 12}, api.expected, "previews check nothing; the apply sends the previewed generation")
}

func TestRunRollback_ReportsABindingChangedJustBeforeTheApply(t *testing.T) {
	first := newFakeAPI().preview
	var sentGeneration int64
	confirmer, _ := answer(true, nil)
	err := RunRollback(context.Background(), RollbackOptions{Kind: testKind, Binding: testBindingName, Revision: 1,
		Out: io.Discard, Confirm: confirmer},
		func(_ context.Context, _ *int64, dryRun bool, expected int64) (*gen.RollbackResponse, error) {
			if dryRun {
				return first, nil
			}
			sentGeneration = expected
			return nil, errors.New("The binding changed since the rollback was previewed: release binding " +
				"\"api-dev\" is at generation 13, not 12. Preview the rollback again")
		})
	require.ErrorContains(t, err, "The binding changed since the rollback was previewed")
	assert.Equal(t, int64(12), sentGeneration)
}

func TestRunRollback_YesSendsNoGeneration(t *testing.T) {
	api := newFakeAPI()
	_, err := run(t, api, RollbackOptions{Yes: true})
	require.NoError(t, err)
	assert.Equal(t, []int64{0}, api.expected, "--yes applies without a preview, so there is no state to hold it to")
}

func TestRunRollback_ExplicitRevisionIsSentAsGiven(t *testing.T) {
	api := newFakeAPI()
	confirmer, _ := answer(true, nil)
	_, err := run(t, api, RollbackOptions{Revision: 1, Confirm: confirmer})
	require.NoError(t, err)
	for _, target := range api.targets {
		require.NotNil(t, target)
		assert.Equal(t, int64(1), *target)
	}
}

func TestGetRollbackRevision(t *testing.T) {
	newCmd := func() *cobra.Command {
		cmd := &cobra.Command{Use: "rollback"}
		AddRollbackRevision(cmd)
		return cmd
	}

	cmd := newCmd()
	got, err := GetRollbackRevision(cmd)
	require.NoError(t, err)
	assert.Equal(t, int64(0), got, "no --revision: the previously active revision")

	cmd = newCmd()
	require.NoError(t, cmd.Flags().Set("revision", "3"))
	got, err = GetRollbackRevision(cmd)
	require.NoError(t, err)
	assert.Equal(t, int64(3), got)

	cmd = newCmd()
	require.NoError(t, cmd.Flags().Set("revision", "0"))
	_, err = GetRollbackRevision(cmd)
	require.ErrorContains(t, err, "--revision must be at least 1", "--revision 0 is not a request for the previous revision")
}

func TestParseRevisionName(t *testing.T) {
	valid := map[string]int64{
		"frontend-development-r3":    3,  // object name
		"frontend-r12":               12, // display name, {component}-r{N}
		"frontend-20260803-1-r4":     4,  // name with digits and dashes
		"my-r-service-production-r7": 7,  // "-r" inside the binding name
		"r3":                         3,
		"3":                          3,
	}
	for name, want := range valid {
		got, err := ParseRevisionName(name)
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
	}
	n, err := ParseRevisionName(" r5 ")
	require.NoError(t, err, "surrounding spaces are ignored")
	assert.Equal(t, int64(5), n)

	for _, name := range []string{"", "r", "r0", "0", "frontend", "frontend-r", "frontend-r03", "frontend-rx", "-r3", "frontend-r3a"} {
		_, err := ParseRevisionName(name)
		assert.Error(t, err, name)
	}
}

func TestRevisionFromArgs(t *testing.T) {
	newCmd := func() *cobra.Command {
		cmd := &cobra.Command{Use: "get"}
		AddRevision(cmd)
		return cmd
	}

	cmd := newCmd()
	n, err := RevisionFromArgs(cmd, []string{"api-dev-r4"})
	require.NoError(t, err)
	assert.Equal(t, int64(4), n, "the name alone names the revision")

	cmd = newCmd()
	require.NoError(t, cmd.Flags().Set("revision", "4"))
	n, err = RevisionFromArgs(cmd, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(4), n, "--revision alone still works")

	n, err = RevisionFromArgs(cmd, []string{"api-dev-r4"})
	require.NoError(t, err)
	assert.Equal(t, int64(4), n, "name and --revision may both be given when they agree")

	_, err = RevisionFromArgs(cmd, []string{"api-dev-r5"})
	assert.ErrorContains(t, err, "is revision 5, but --revision is 4")

	_, err = RevisionFromArgs(newCmd(), []string{"api-dev"})
	assert.ErrorContains(t, err, "ending in -r<N>")
}

// deleteAPI records the delete calls RunDelete makes and answers each with the
// error configured for a dry run or a real delete.
type deleteAPI struct {
	calls              []bool // dryRun of each call
	dryRunErr, realErr error
}

func (d *deleteAPI) del(_ context.Context, dryRun bool) (*gen.DeleteBindingRevisionResponse, error) {
	d.calls = append(d.calls, dryRun)
	if dryRun && d.dryRunErr != nil {
		return nil, d.dryRunErr
	}
	if !dryRun && d.realErr != nil {
		return nil, d.realErr
	}
	name := "api-v2-r2"
	return &gen.DeleteBindingRevisionResponse{RevisionName: "api-dev-r2", RevisionDisplayName: &name, Revision: 2, DryRun: dryRun}, nil
}

func runDelete(t *testing.T, api *deleteAPI, opts DeleteOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	opts.Kind, opts.Binding, opts.Revision, opts.Out = testKind, testBindingName, 2, &out
	opts.Target = Row{Name: "api-v2-r2", Cause: "Deploy", Health: "Failed"}
	err := RunDelete(context.Background(), opts, api.del)
	return out.String(), err
}

func TestRunDelete_ConfirmedDeletesAfterTheServerCheck(t *testing.T) {
	api := &deleteAPI{}
	confirmer, asked := answer(true, nil)
	out, err := runDelete(t, api, DeleteOptions{Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{true, false}, api.calls, "checked with a dry run first, then deleted")
	assert.Equal(t, 1, *asked)
	assert.Contains(t, out, `Revision:    api-v2-r2 (revision 2 of release binding "api-dev")`)
	assert.Contains(t, out, "Status:      Inactive")
	assert.Contains(t, out, "Cause:       Deploy")
	assert.Contains(t, out, "Successfully deleted revision 2: api-v2-r2")
}

func TestRunDelete_DeclinedDeletesNothing(t *testing.T) {
	api := &deleteAPI{}
	confirmer, _ := answer(false, nil)
	out, err := runDelete(t, api, DeleteOptions{Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, api.calls)
	assert.Contains(t, out, "Deletion cancelled.")
	assert.NotContains(t, out, "Successfully")
}

func TestRunDelete_YesSkipsTheQuestion(t *testing.T) {
	api := &deleteAPI{}
	confirmer, asked := answer(false, nil)
	out, err := runDelete(t, api, DeleteOptions{Yes: true, Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, 0, *asked)
	assert.Equal(t, []bool{true, false}, api.calls)
	assert.Contains(t, out, "Successfully deleted revision 2")
}

func TestRunDelete_DryRunOnlyChecks(t *testing.T) {
	api := &deleteAPI{}
	confirmer, asked := answer(true, nil)
	out, err := runDelete(t, api, DeleteOptions{DryRun: true, Confirm: confirmer})
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, api.calls)
	assert.Equal(t, 0, *asked)
	assert.Contains(t, out, "Dry run: the revision can be deleted; nothing was changed.")
}

func TestRunDelete_RefusedBeforeAsking(t *testing.T) {
	api := &deleteAPI{dryRunErr: errors.New("Cannot delete revision 2 because it is currently active")}
	confirmer, asked := answer(true, nil)
	out, err := runDelete(t, api, DeleteOptions{Confirm: confirmer})
	require.EqualError(t, err, "Cannot delete revision 2 because it is currently active")
	assert.Equal(t, 0, *asked, "a refused deletion is not offered")
	assert.Equal(t, []bool{true}, api.calls)
	assert.NotContains(t, out, "Successfully")
}

func TestRunDelete_FailureIsNotReportedAsSuccess(t *testing.T) {
	api := &deleteAPI{realErr: errors.New("Revision \"api-dev-r2\" changed while it was being deleted; retry")}
	_, asked := answer(true, nil)
	out, err := runDelete(t, api, DeleteOptions{Yes: true})
	require.ErrorContains(t, err, "changed while it was being deleted")
	assert.Equal(t, 0, *asked)
	assert.NotContains(t, out, "Successfully")
}

func TestRunDelete_NoTerminalNeedsYes(t *testing.T) {
	api := &deleteAPI{}
	confirmer, _ := answer(false, errors.New("stdin is not a terminal; pass --yes to proceed without confirmation"))
	_, err := runDelete(t, api, DeleteOptions{Confirm: confirmer})
	require.ErrorContains(t, err, "pass --yes")
	assert.Equal(t, []bool{true}, api.calls, "nothing is deleted")
}

// sequence returns a RollbackFunc answering dry runs with previews in turn,
// and recording whether an apply was sent.
func sequence(previews ...*gen.RollbackResponse) (RollbackFunc, *bool) {
	applied := false
	next := 0
	return func(_ context.Context, _ *int64, dryRun bool, _ int64) (*gen.RollbackResponse, error) {
		if !dryRun {
			applied = true
			return previews[len(previews)-1], nil
		}
		p := previews[min(next, len(previews)-1)]
		next++
		return p, nil
	}, &applied
}

func TestRunRollback_RefusesWhenTheActiveRevisionChangedAfterThePreview(t *testing.T) {
	first := newFakeAPI().preview
	later := *first
	later.RevertedFrom = ptr(int64(4)) // someone deployed r4 after the preview
	rollback, applied := sequence(first, &later)
	confirmer, _ := answer(true, nil)

	var out bytes.Buffer
	err := RunRollback(context.Background(), RollbackOptions{Kind: testKind, Binding: testBindingName, Revision: 1,
		Out: &out, Confirm: confirmer}, rollback)
	require.ErrorContains(t, err, "the active revision changed from 3 to 4 since the preview; nothing was changed")
	assert.False(t, *applied, "the confirmed rollback is not applied over a deploy the user did not see")
}

func TestRunRollback_RefusesWhenTheBindingChangedAfterThePreview(t *testing.T) {
	first := newFakeAPI().preview
	later := *first
	later.BindingGeneration = ptr(int64(13)) // a deploy the controller has not recorded yet
	rollback, applied := sequence(first, &later)
	confirmer, _ := answer(true, nil)

	err := RunRollback(context.Background(), RollbackOptions{Kind: testKind, Binding: testBindingName, Revision: 1,
		Out: io.Discard, Confirm: confirmer}, rollback)
	require.ErrorContains(t, err, "the binding changed (generation 12, now 13) since the preview; nothing was changed")
	assert.False(t, *applied)
}

func TestRunRollback_RefusesOnAWarningThePreviewDidNotShow(t *testing.T) {
	first := newFakeAPI().preview
	later := *first
	later.Warnings = append(append([]gen.RollbackWarning{}, first.Warnings...),
		gen.RollbackWarning{Code: gen.SecretReferenceDrift, Message: "SecretReference \"db\" no longer exists"})
	rollback, applied := sequence(first, &later)
	confirmer, _ := answer(true, nil)

	var out bytes.Buffer
	err := RunRollback(context.Background(), RollbackOptions{Kind: testKind, Binding: testBindingName, Revision: 1,
		Out: &out, Confirm: confirmer}, rollback)
	require.ErrorContains(t, err, "a new warning appeared (SecretReferenceDrift")
	assert.False(t, *applied)
}

func TestLiteral_EscapesControlCharacters(t *testing.T) {
	assert.Equal(t, `fix \x1b[31mred\x1b[0m \u009b`, literal("fix \x1b[31mred\x1b[0m \u009b"))
	assert.Equal(t, `two\nlines\tand tab\r`, literal("two\nlines\tand tab\r"),
		"a message cannot start a line that looks like occ output")
	assert.Equal(t, `a\u2028b\u2029c`, literal("a\u2028b\u2029c"), "nor with a Unicode line separator")
	assert.Equal(t, `safe\u202eevil\u200b`, literal("safe\u202eevil\u200b"), "format characters are escaped")
	assert.Equal(t, "naïve 日本語 ✓", literal("naïve 日本語 ✓"), "printable text is kept as it is")
	assert.Equal(t, `bell\x07`, shortMessage("bell\a"))
}

func TestCheckRevisionName(t *testing.T) {
	assert.NoError(t, CheckRevisionName("", "api-dev-r2", "api-r2"), "a number names no binding")
	assert.NoError(t, CheckRevisionName("api-dev-r2", "api-dev-r2", "api-r2"))
	assert.NoError(t, CheckRevisionName("api-r2", "api-dev-r2", "api-r2"))
	assert.ErrorContains(t, CheckRevisionName("api-prod-r2", "api-dev-r2", "api-r2"),
		`revision "api-prod-r2" is not a revision of this binding`)
	assert.Equal(t, "", NameArg("2"))
	assert.Equal(t, "", NameArg("r2"))
	assert.Equal(t, "api-prod-r2", NameArg(" api-prod-r2 "))
}

func TestConfirm_ReadErrorIsNoConfirmation(t *testing.T) {
	ok, err := confirm(iotest.ErrReader(errors.New("broken pipe")), io.Discard, "Delete?")
	require.Error(t, err)
	assert.False(t, ok)
	ok, err = confirm(strings.NewReader("y"), io.Discard, "Delete?")
	require.NoError(t, err)
	assert.True(t, ok, "an answer at the end of input still counts")
}

func TestRevisionFromArgs_RejectsAnExplicitZero(t *testing.T) {
	cmd := &cobra.Command{Use: "get"}
	AddRevision(cmd)
	require.NoError(t, cmd.Flags().Set("revision", "0"))
	_, err := RevisionFromArgs(cmd, []string{"api-dev-r2"})
	require.ErrorContains(t, err, "--revision must be at least 1")
}

func TestWithChangeMessage_WithoutAMessageRemovesALeftoverOne(t *testing.T) {
	meta := gen.ObjectMeta{Annotations: &map[string]string{
		openchoreov1alpha1.AnnotationKeyChangeMessage: "fix checkout timeout",
		"example.com/kept":                            "yes",
	}}
	WithChangeMessage(&meta, "")
	assert.Equal(t, map[string]string{"example.com/kept": "yes"}, *meta.Annotations,
		"a deploy without --message does not carry the previous deploy's reason")

	WithChangeMessage(&meta, "roll forward")
	assert.Equal(t, "roll forward", (*meta.Annotations)[openchoreov1alpha1.AnnotationKeyChangeMessage])

	empty := gen.ObjectMeta{}
	WithChangeMessage(&empty, "")
	assert.Nil(t, empty.Annotations)
}
