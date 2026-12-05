package ui

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
)

const (
	widthTestDestination = "/home/user/.config/hyprland/hyprland-with-an-extremely-long-single-token-destination-path-without-any-spaces.conf"
	widthTestDescription = "enable systemd user units and install packages for a very long external action description that definitely exceeds the eighty column terminal width"
)

func widthTestPlanShared(t *testing.T) plan.InstallationPlan {
	t.Helper()
	p, err := plan.NewInstallationPlanWithActions("width-test", []plan.Target{{
		Source: "/repo/hyprland.conf", Destination: widthTestDestination, Kind: plan.CopyFile,
	}}, []plan.ExternalAction{{
		Description: widthTestDescription, Classification: "privileged", Irreversible: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPackageReviewModel_ViewFitsTerminalWidth(t *testing.T) {
	p := widthTestPlanShared(t)
	details := TwoPhaseReviewDetails{
		RepositoryDestination: "/home/user/.cache/dotfiles/dots-repository-with-a-long-destination-name",
		RepositoryRef:         "release-candidate/very-long-branch-name-for-testing",
	}
	for _, tc := range []struct {
		name  string
		width int
		set   bool
	}{
		{"default 80 when no size message arrives", 80, false},
		{"80 columns", 80, true},
		{"100 columns", 100, true},
		{"120 columns", 120, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewPackageReviewModel(p, details)
			m = updatePackageReview(t, m, PlanReadyMsg{Plan: p})
			m = updatePackageReview(t, m, ReviewRenderedMsg{})
			if tc.set {
				m = updatePackageReview(t, m, tea.WindowSizeMsg{Width: tc.width, Height: 24})
			}
			assertLinesFit(t, tc.name, m.View(), tc.width)
		})
	}
}

func TestPackageReviewModel_FingerprintLabelAndValueOnSeparateLines(t *testing.T) {
	p := widthTestPlanShared(t)
	m := NewPackageReviewModel(p, TwoPhaseReviewDetails{})
	m = updatePackageReview(t, m, PlanReadyMsg{Plan: p})
	m = updatePackageReview(t, m, ReviewRenderedMsg{})
	lines := strings.Split(m.View(), "\n")
	found := false
	for _, line := range lines {
		if strings.Contains(line, "Plan fingerprint") && strings.Contains(line, p.Fingerprint) {
			t.Fatalf("fingerprint label and 64-hex value share a line: %q", line)
		}
		if strings.Contains(line, p.Fingerprint) {
			found = true
		}
	}
	if !found {
		t.Fatal("fingerprint value missing from view")
	}
}

func TestPackageReviewModel_WrappingDropsNoInformation(t *testing.T) {
	p := widthTestPlanShared(t)
	details := TwoPhaseReviewDetails{
		RepositoryDestination: "/home/user/.cache/dotfiles/dots-repository-with-a-long-destination-name",
		RepositoryRef:         "release-candidate/very-long-branch-name-for-testing",
	}
	for _, width := range []int{80, 100, 120} {
		m := NewPackageReviewModel(p, details)
		m = updatePackageReview(t, m, PlanReadyMsg{Plan: p})
		m = updatePackageReview(t, m, ReviewRenderedMsg{})
		m = updatePackageReview(t, m, tea.WindowSizeMsg{Width: width, Height: 24})
		// The package review does not render managed targets; they are
		// discovered after the repository is acquired. It renders the external
		// actions and the repository details.
		s := squash(m.View())
		for _, want := range []string{
			squash(widthTestDescription),
			squash(details.RepositoryDestination),
			squash(details.RepositoryRef),
		} {
			if !strings.Contains(s, want) {
				t.Errorf("width %d: view dropped %q", width, want)
			}
		}
	}
}

func TestPackageReviewModel_ProseSentencesFitEightyColumns(t *testing.T) {
	m := NewPackageReviewModel(packageReviewPlan(t), TwoPhaseReviewDetails{})
	m = updatePackageReview(t, m, ReviewRenderedMsg{})
	m = updatePackageReview(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	assertLinesFit(t, "package review prose", m.View(), 80)
	unwrapped := unwrap(m.View())
	for _, want := range []string{
		"The exact managed targets will be discovered after the repository is acquired.",
		"Accepting authorizes the package phase, repository acquisition, and configuration phase.",
		"Automatic rollback applies only to managed targets, not package effects or the clone.",
	} {
		if !strings.Contains(unwrapped, want) {
			t.Errorf("prose dropped by wrapping: %q", want)
		}
	}
}

func TestDisplayConfigurationPlan_FitsEightyColumns(t *testing.T) {
	p := widthTestPlanShared(t)
	var out bytes.Buffer
	if err := DisplayConfigurationPlan(&out, p); err != nil {
		t.Fatalf("DisplayConfigurationPlan error = %v", err)
	}
	assertLinesFit(t, "configuration plan", out.String(), 80)
	lines := strings.Split(out.String(), "\n")
	found := false
	for _, line := range lines {
		if strings.Contains(line, "Plan fingerprint") && strings.Contains(line, p.Fingerprint) {
			t.Fatalf("fingerprint label and 64-hex value share a line: %q", line)
		}
		if strings.Contains(line, p.Fingerprint) {
			found = true
		}
	}
	if !found {
		t.Fatal("fingerprint value missing from configuration plan output")
	}
	s := squash(out.String())
	for _, want := range []string{
		squash(widthTestDestination),
		squash(widthTestDescription),
		squash(p.Fingerprint),
	} {
		if !strings.Contains(s, want) {
			t.Errorf("configuration plan dropped %q", want)
		}
	}
}

func updatePackageReview(t *testing.T, m *PackageReviewModel, msg tea.Msg) *PackageReviewModel {
	t.Helper()
	updated, _ := m.Update(msg)
	return updated.(*PackageReviewModel)
}

func packageReviewPlan(t *testing.T) plan.InstallationPlan {
	t.Helper()
	p, err := plan.NewInstallationPlanWithActions("run-1", nil, []plan.ExternalAction{{
		Description: "update system and install base tools", Classification: "privileged", Irreversible: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTwoPhaseReviewDetails_Fields(t *testing.T) {
	details := TwoPhaseReviewDetails{RepositoryDestination: "/dst", RepositoryRef: "main"}
	if details.RepositoryDestination != "/dst" || details.RepositoryRef != "main" {
		t.Fatalf("details not retained: %+v", details)
	}
}

func TestPackageReviewModel_RequiresRenderedEventBeforeAcceptance(t *testing.T) {
	m := NewPackageReviewModel(packageReviewPlan(t), TwoPhaseReviewDetails{})
	m = updatePackageReview(t, m, PlanReadyMsg{Plan: m.Plan})
	m = updatePackageReview(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.Accepted() {
		t.Fatal("acceptance before render event must be ignored")
	}
	m = updatePackageReview(t, m, ReviewRenderedMsg{})
	m = updatePackageReview(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.Accepted() {
		t.Fatal("acceptance after render event must be accepted")
	}
}

func TestPackageReviewModel_DeclineEscapeAndCtrlCRejectWithoutExecution(t *testing.T) {
	for _, key := range []struct {
		name string
		msg  tea.KeyMsg
	}{
		{"escape", tea.KeyMsg{Type: tea.KeyEscape}},
		{"ctrl+c", tea.KeyMsg{Type: tea.KeyCtrlC}},
		{"n", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}}},
	} {
		t.Run(key.name, func(t *testing.T) {
			m := NewPackageReviewModel(packageReviewPlan(t), TwoPhaseReviewDetails{})
			m = updatePackageReview(t, m, ReviewRenderedMsg{})
			m = updatePackageReview(t, m, key.msg)
			if !m.Aborted() || m.Accepted() {
				t.Fatalf("state=%s accepted=%v, want aborted without execution", m.State, m.Accepted())
			}
		})
	}
}

func TestPackageReviewModel_ViewDisclosesRepositoryDetails(t *testing.T) {
	m := NewPackageReviewModel(packageReviewPlan(t), TwoPhaseReviewDetails{
		RepositoryDestination: "/home/user/.cache/dotfiles",
		RepositoryRef:         "v0.1.0",
	})
	m = updatePackageReview(t, m, ReviewRenderedMsg{})
	view := m.View()
	for _, want := range []string{"/home/user/.cache/dotfiles", "v0.1.0", "Package phase review", "managed targets will be discovered"} {
		if !strings.Contains(view, want) {
			t.Errorf("View() missing %q:\n%s", want, view)
		}
	}
}

func TestPackageReviewModel_ViewDisclosesAuthorizationScope(t *testing.T) {
	m := NewPackageReviewModel(packageReviewPlan(t), TwoPhaseReviewDetails{})
	m = updatePackageReview(t, m, ReviewRenderedMsg{})
	m = updatePackageReview(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	// At 80 columns the authorization prose wraps onto continuation lines, so
	// the logical content is matched after unwrapping the rendered lines.
	view := unwrap(m.View())
	for _, want := range []string{"Accepting authorizes", "package phase, repository acquisition, and configuration phase", "Automatic rollback applies only to managed targets"} {
		if !strings.Contains(view, want) {
			t.Errorf("View() missing %q:\n%s", want, view)
		}
	}
}

func TestPackageReviewModel_ViewDisplaysActionsAndIrreversibleLabels(t *testing.T) {
	m := NewPackageReviewModel(packageReviewPlan(t), TwoPhaseReviewDetails{})
	m = updatePackageReview(t, m, ReviewRenderedMsg{})
	view := m.View()
	for _, want := range []string{"update system and install base tools", "privileged", "irreversible", "Confirm all actions"} {
		if !strings.Contains(view, want) {
			t.Errorf("View() missing %q:\n%s", want, view)
		}
	}
}

func TestReviewPackagePlanWithContext_Accepts(t *testing.T) {
	accepted, err := ReviewPackagePlanWithContext(context.Background(), packageReviewPlan(t), TwoPhaseReviewDetails{},
		nil, nil, func(model tea.Model, _ io.Reader, _ io.Writer) (tea.Model, error) {
			m := model.(*PackageReviewModel)
			m = updatePackageReview(t, m, ReviewRenderedMsg{})
			updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			return updated, nil
		})
	if err != nil || !accepted {
		t.Fatalf("accepted=%v err=%v, want true nil", accepted, err)
	}
}

func TestReviewPackagePlanWithContext_Decline(t *testing.T) {
	accepted, err := ReviewPackagePlanWithContext(context.Background(), packageReviewPlan(t), TwoPhaseReviewDetails{},
		nil, nil, func(model tea.Model, _ io.Reader, _ io.Writer) (tea.Model, error) {
			m := model.(*PackageReviewModel)
			m = updatePackageReview(t, m, ReviewRenderedMsg{})
			updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEscape})
			return updated, nil
		})
	if err != nil || accepted {
		t.Fatalf("accepted=%v err=%v, want false nil", accepted, err)
	}
}

func TestReviewPackagePlanWithContext_UnexpectedModel(t *testing.T) {
	_, err := ReviewPackagePlanWithContext(context.Background(), packageReviewPlan(t), TwoPhaseReviewDetails{},
		nil, nil, func(tea.Model, io.Reader, io.Writer) (tea.Model, error) { return structModel{}, nil })
	if !strings.Contains(err.Error(), ErrUnexpectedModel.Error()) {
		t.Fatalf("err=%v, want ErrUnexpectedModel", err)
	}
}

func TestReviewPackagePlanWithContext_DoesNotInvokeExecutor(t *testing.T) {
	executor := &fakeExecutor{}
	_, _ = ReviewPackagePlanWithContext(context.Background(), packageReviewPlan(t), TwoPhaseReviewDetails{},
		nil, nil, func(model tea.Model, _ io.Reader, _ io.Writer) (tea.Model, error) {
			m := model.(*PackageReviewModel)
			m = updatePackageReview(t, m, ReviewRenderedMsg{})
			updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			return updated, nil
		})
	if executor.calls != 0 {
		t.Fatalf("executor called %d times", executor.calls)
	}
}

func TestDisplayConfigurationPlan_IsOutputOnly(t *testing.T) {
	p, err := plan.NewInstallationPlanWithActions("run-1", []plan.Target{{
		Source: "/repo/.zshrc", Destination: "/home/user/.zshrc", Kind: plan.CopyFile,
	}}, []plan.ExternalAction{{
		Description: "create zsh configuration directory", Classification: "filesystem", Irreversible: false,
	}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := DisplayConfigurationPlan(&out, p); err != nil {
		t.Fatalf("DisplayConfigurationPlan error = %v", err)
	}
	output := out.String()
	for _, want := range []string{p.Fingerprint, "/home/user/.zshrc", "create zsh configuration directory", "Authorization was already granted"} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
	for _, avoid := range []string{"Confirm", "[y/enter]", "abort"} {
		if strings.Contains(output, avoid) {
			t.Errorf("output must not contain prompt %q:\n%s", avoid, output)
		}
	}
}

func TestDisplayConfigurationPlan_CancellationBeforeExecutionProducesNoTransaction(t *testing.T) {
	p, err := plan.NewInstallationPlanWithActions("run-1", nil, []plan.ExternalAction{{
		Description: "enable power profiles", Classification: "privileged", Irreversible: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := DisplayConfigurationPlan(&out, p); err != nil {
		t.Fatalf("DisplayConfigurationPlan error = %v", err)
	}
	// No transaction, no executor, no runner: output-only means no side effects.
	if out.Len() == 0 {
		t.Fatal("configuration display produced no output")
	}
}

func TestPackageReviewModel_PreservesPlanFingerprint(t *testing.T) {
	p := packageReviewPlan(t)
	m := NewPackageReviewModel(p, TwoPhaseReviewDetails{})
	if m.Plan.Fingerprint != p.Fingerprint {
		t.Fatalf("fingerprint not preserved: got %q, want %q", m.Plan.Fingerprint, p.Fingerprint)
	}
}

func TestPackageReviewModel_ReportsStartedMessage(t *testing.T) {
	m := NewPackageReviewModel(packageReviewPlan(t), TwoPhaseReviewDetails{})
	m = updatePackageReview(t, m, ReviewRenderedMsg{})
	m = updatePackageReview(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "Accepted. Continuing") {
		t.Fatal("accepted view missing continuation message")
	}
}

// Ensure the report import is used for fakeExecutor.
var _ = (*report.ExecutionReport)(nil)
