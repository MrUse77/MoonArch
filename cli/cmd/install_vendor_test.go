package cmd

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer"
	"github.com/MrUse77/dots-cli/pkg/installer/plan"
)

// vendorPackageList returns the packages the configured-package action would
// install for the given options.
func vendorPackageList(t *testing.T, opts plan.Options) []string {
	t.Helper()
	actions, err := installer.NewActionCatalog().PackageActions(t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actions {
		if a.Description == "install configured packages" && a.Command.Name == "paru" {
			return a.Command.Args[3:]
		}
	}
	t.Fatal("install configured packages action is missing")
	return nil
}

// The --vendor flag and the interactive prompt must produce the same vendor
// and therefore the same package set for the same answer. The answer is the
// single source of truth (plan.Options.GPUVendor); only how it is obtained
// differs.
func TestResolveGPUVendor_FlagAndPromptAgree(t *testing.T) {
	for _, answer := range []string{"amd", "nvidia", "intel", "none"} {
		flagDeps := installDependencies{vendor: plan.GPUVendor(answer)}
		promptDeps := installDependencies{
			input:     strings.NewReader(answer + "\n"),
			out:       &bytes.Buffer{},
			askVendor: askGPUVendor,
		}

		vFlag, err := resolveGPUVendor(flagDeps)
		if err != nil {
			t.Fatalf("flag path: %v", err)
		}
		vPrompt, err := resolveGPUVendor(promptDeps)
		if err != nil {
			t.Fatalf("prompt path: %v", err)
		}
		if vFlag != vPrompt {
			t.Errorf("answer %q: flag vendor = %q, prompt vendor = %q", answer, vFlag, vPrompt)
		}
		if !vFlag.Valid() {
			t.Errorf("answer %q resolved to invalid vendor %q", answer, vFlag)
		}

		flagSet := vendorPackageList(t, plan.Options{GPUVendor: vFlag})
		promptSet := vendorPackageList(t, plan.Options{GPUVendor: vPrompt})
		if !reflect.DeepEqual(flagSet, promptSet) {
			t.Errorf("answer %q: flag set = %v, prompt set = %v", answer, flagSet, promptSet)
		}
	}

	amd := vendorPackageList(t, plan.Options{GPUVendor: plan.GPUVendorAMD})
	if !contains(amd, "corectrl") {
		t.Errorf("AMD answer did not arm corectrl: %v", amd)
	}
	none := vendorPackageList(t, plan.Options{GPUVendor: plan.GPUVendorNone})
	if contains(none, "corectrl") {
		t.Errorf("none answer installed corectrl: %v", none)
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// The prompt never invents an answer: EOF without an answer is an error.
func TestAskGPUVendor_EOFWithoutAnswerErrors(t *testing.T) {
	out := &bytes.Buffer{}
	vendor, err := askGPUVendor(strings.NewReader(""), out)
	if err == nil {
		t.Fatalf("empty input returned vendor %q instead of an error", vendor)
	}
	if vendor != "" {
		t.Errorf("empty input returned vendor %q", vendor)
	}
}

// The prompt loops on invalid answers and accepts the canonical values, the
// Spanish "ninguna" and the numeric options.
func TestAskGPUVendor_Answers(t *testing.T) {
	tests := []struct {
		input string
		want  plan.GPUVendor
	}{
		{input: "amd\n", want: plan.GPUVendorAMD},
		{input: "1\n", want: plan.GPUVendorAMD},
		{input: "nvidia\n", want: plan.GPUVendorNVIDIA},
		{input: " 2 \n", want: plan.GPUVendorNVIDIA},
		{input: "intel\n", want: plan.GPUVendorIntel},
		{input: "none\n", want: plan.GPUVendorNone},
		{input: "ninguna\n", want: plan.GPUVendorNone},
		{input: "banana\nintel\n", want: plan.GPUVendorIntel},
	}
	for _, tt := range tests {
		out := &bytes.Buffer{}
		vendor, err := askGPUVendor(strings.NewReader(tt.input), out)
		if err != nil {
			t.Errorf("input %q: %v", tt.input, err)
			continue
		}
		if vendor != tt.want {
			t.Errorf("input %q: vendor = %q, want %q", tt.input, vendor, tt.want)
		}
	}
	out := &bytes.Buffer{}
	if _, err := askGPUVendor(strings.NewReader("banana\nintel\n"), out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "banana") {
		t.Errorf("invalid answer not reported: %q", out.String())
	}
}

// An invalid --vendor value is rejected with the valid alternatives, and a
// valid one is parsed case-insensitively.
func TestParseGPUVendor_FlagValidation(t *testing.T) {
	if _, ok := plan.ParseGPUVendor("matrox"); ok {
		t.Error("unknown vendor accepted")
	}
	if v, ok := plan.ParseGPUVendor("NVIDIA"); !ok || v != plan.GPUVendorNVIDIA {
		t.Errorf("case-insensitive parse = %q, %v", v, ok)
	}
}

// The install command registers the --vendor flag, and runInstall rejects an
// invalid value before any flow runs.
func TestInstallVendorFlag_RegisteredAndValidated(t *testing.T) {
	flag := installCmd.Flags().Lookup("vendor")
	if flag == nil {
		t.Fatal("--vendor flag is not registered on the install command")
	}
	if !strings.Contains(flag.Usage, "nvidia") {
		t.Errorf("--vendor usage does not document the values: %q", flag.Usage)
	}

	if err := installCmd.Flags().Set("vendor", "matrox"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := installCmd.Flags().Set("vendor", ""); err != nil {
			t.Fatal(err)
		}
	}()
	err := runInstall(installCmd, nil)
	if err == nil {
		t.Fatal("invalid --vendor accepted")
	}
	if !strings.Contains(err.Error(), "amd, nvidia, intel, none") {
		t.Errorf("error does not list valid values: %v", err)
	}
}
