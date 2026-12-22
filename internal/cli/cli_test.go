package cli

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rogsiel/medic/internal/check"
	"github.com/Rogsiel/medic/internal/config"
	"github.com/Rogsiel/medic/internal/docs"
)

func run(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	out, _ := os.Create(filepath.Join(dir, "out"))
	errf, _ := os.Create(filepath.Join(dir, "err"))
	code := Execute("test", args, strings.NewReader(stdin), out, errf)
	out.Close()
	errf.Close()
	o, _ := os.ReadFile(out.Name())
	e, _ := os.ReadFile(errf.Name())
	return code, string(o), string(e)
}

func withoutCI(t *testing.T) {
	t.Helper()
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")
}

const cfg = `version: 1
checks:
  ok:
    type: exec
    command: ["true"]
  warn:
    type: exec
    shell: exit 1
    allow_failure: true
`

func TestRunExitCodes(t *testing.T) {
	withoutCI(t)
	if code, out, _ := run(t, cfg, "-c", "-", "--no-color"); code != 0 || !strings.Contains(out, "healthy") {
		t.Fatalf("code %d out %q", code, out)
	}
	if code, _, _ := run(t, cfg, "-c", "-", "--fail-on", "warning", "-q"); code != 1 {
		t.Fatalf("fail-on warning: %d", code)
	}
	if code, _, errOut := run(t, "version: 1\nchecks: {a: {type: nope}}", "-c", "-"); code != 2 || !strings.Contains(errOut, "unknown check type") {
		t.Fatalf("config error: %d %q", code, errOut)
	}
	if code, _, _ := run(t, cfg, "-c", "-", "--only", "missing"); code != 2 {
		t.Fatalf("bad --only: %d", code)
	}
	if code, _, _ := run(t, cfg, "-c", "-", "--bogus"); code != 2 {
		t.Fatalf("bad flag: %d", code)
	}
}

type junitXML struct {
	XMLName  xml.Name `xml:"testsuite"`
	Tests    int      `xml:"tests,attr"`
	Failures int      `xml:"failures,attr"`
	Errors   int      `xml:"errors,attr"`
	Skipped  int      `xml:"skipped,attr"`
	Cases    []struct {
		Name    string `xml:"name,attr"`
		Failure *struct {
			Message string `xml:"message,attr"`
		} `xml:"failure"`
		Error     *struct{} `xml:"error"`
		Skipped   *struct{} `xml:"skipped"`
		SystemOut string    `xml:"system-out"`
	} `xml:"testcase"`
}

func decodeJUnit(t *testing.T, path string) junitXML {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var j junitXML
	if err := xml.Unmarshal(src, &j); err != nil {
		t.Fatalf("invalid JUnit XML %s: %v\n%s", path, err, src)
	}
	return j
}

func TestJUnitWarningPolicyOverrides(t *testing.T) {
	withoutCI(t)
	const strictCfg = "fail_on: warning\n" + cfg
	for _, tc := range []struct {
		name        string
		src         string
		args        []string
		wantCode    int
		wantFailOn  string
		wantFailure int
		warnFails   bool
	}{
		{"default config", cfg, nil, 0, "failure", 0, false},
		{"config fail_on warning", strictCfg, nil, 1, "warning", 1, true},
		{"cli fail-on warning", cfg, []string{"--fail-on", "warning"}, 1, "warning", 1, true},
		{"cli fail-on failure overrides config", strictCfg, []string{"--fail-on", "failure"}, 0, "failure", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			junitPath := filepath.Join(dir, "medic.xml")
			jsonPath := filepath.Join(dir, "medic.json")
			args := append([]string{"-c", "-", "--quiet", "--no-color", "-o", "junit=" + junitPath, "-o", "json=" + jsonPath}, tc.args...)
			code, out, errOut := run(t, tc.src, args...)
			if code != tc.wantCode {
				t.Fatalf("exit %d, want %d (stdout %q, stderr %q)", code, tc.wantCode, out, errOut)
			}

			j := decodeJUnit(t, junitPath)
			if j.Tests != 2 || j.Failures != tc.wantFailure || j.Errors != 0 || j.Skipped != 0 {
				t.Fatalf("suite counts: %+v", j)
			}
			seen := map[string]bool{}
			for _, c := range j.Cases {
				seen[c.Name] = true
				switch c.Name {
				case "ok":
					if c.Failure != nil || c.Error != nil || c.Skipped != nil || c.SystemOut != "" {
						t.Fatalf("passed case: %+v", c)
					}
				case "warn":
					if tc.warnFails {
						if c.Failure == nil || c.SystemOut != "" {
							t.Fatalf("warn should be a failure: %+v", c)
						}
					} else if c.Failure != nil || !strings.Contains(c.SystemOut, "WARNING: ") {
						t.Fatalf("warn should pass with a note: %+v", c)
					}
				default:
					t.Fatalf("unexpected case %q", c.Name)
				}
			}
			if !seen["ok"] || !seen["warn"] {
				t.Fatalf("missing cases: %+v", j.Cases)
			}

			src, err := os.ReadFile(jsonPath)
			if err != nil {
				t.Fatal(err)
			}
			var rep struct {
				FailOn   string `json:"fail_on"`
				ExitCode int    `json:"exit_code"`
				Summary  struct {
					Passed  int `json:"passed"`
					Warning int `json:"warning"`
				} `json:"summary"`
				Checks []struct {
					ID      string `json:"id"`
					Status  string `json:"status"`
					Message string `json:"message"`
				} `json:"checks"`
			}
			if err := json.Unmarshal(src, &rep); err != nil {
				t.Fatal(err)
			}
			if rep.FailOn != tc.wantFailOn || rep.ExitCode != tc.wantCode ||
				rep.Summary.Passed != 1 || rep.Summary.Warning != 1 {
				t.Fatalf("JSON report: %+v", rep)
			}
			for _, c := range rep.Checks {
				if c.ID == "warn" && (c.Status != "warning" || !strings.HasPrefix(c.Message, "allowed failure: ")) {
					t.Fatalf("warning status not preserved: %+v", c)
				}
			}
		})
	}
}

func TestJSONToStdoutMovesHumanToStderr(t *testing.T) {
	withoutCI(t)
	code, out, errOut := run(t, cfg, "-c", "-", "-o", "json=-", "--no-color")
	if code != 0 {
		t.Fatal(code)
	}
	var rep map[string]any
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("stdout is not pure JSON: %v\n%s", err, out)
	}
	if rep["exit_code"].(float64) != 0 || !strings.Contains(errOut, "healthy") {
		t.Fatalf("%v / %q", rep["exit_code"], errOut)
	}
}

func TestQuietGitHubAnnotationsLeaveStdoutAsJSON(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(t.TempDir(), "summary.md"))
	code, out, stderr := run(t, cfg, "-c", "-", "--quiet", "--fail-on", "warning", "-o", "json=-")
	if code != 1 || !json.Valid([]byte(out)) || !strings.Contains(stderr, "::warning title=medic warn::") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}

func TestValidationRedactsDeclaredSecrets(t *testing.T) {
	t.Setenv("MEDIC_TEST_SECRET", "unique-\"secret\"")
	src := "version: 1\nchecks: {a: {type: cpu, timeout: '${MEDIC_TEST_SECRET}'}}\nsecrets: [MEDIC_TEST_SECRET]\n"
	for _, args := range [][]string{{"-c", "-"}, {"validate", "-c", "-", "--format", "json"}} {
		code, out, stderr := run(t, src, args...)
		combined := out + stderr
		if code != 2 || strings.Contains(combined, "unique-") || !strings.Contains(combined, "***") || !strings.Contains(combined, "checks.a.timeout") {
			t.Fatalf("exit %d, stdout %q, stderr %q", code, out, stderr)
		}
	}
}

func TestReportRedactsPluginDetailKeys(t *testing.T) {
	withoutCI(t)
	t.Setenv("MEDIC_TEST_SECRET", "redact-me")
	src := `version: 1
secrets: [MEDIC_TEST_SECRET]
checks:
  plugin:
    type: exec
    tags: ['${MEDIC_TEST_SECRET}']
    output: json
    shell: |
      printf '%s' '{"status":"passed","details":{"top-${MEDIC_TEST_SECRET}":[{"nested-${MEDIC_TEST_SECRET}":"${MEDIC_TEST_SECRET}"}],"keep":42}}'
`
	code, out, stderr := run(t, src, "-c", "-", "--quiet", "-o", "json=-")
	var report struct {
		Checks []struct {
			Tags    []string
			Details map[string]json.RawMessage
		}
	}
	if code != 0 || strings.Contains(out+stderr, "redact-me") || json.Unmarshal([]byte(out), &report) != nil || len(report.Checks) != 1 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, stderr)
	}
	r := report.Checks[0]
	var details []map[string]string
	if len(r.Tags) != 1 || r.Tags[0] != "***" || string(r.Details["keep"]) != "42" || json.Unmarshal(r.Details["top-***"], &details) != nil || len(details) != 1 || details[0]["nested-***"] != "***" {
		t.Fatalf("incorrectly redacted report: %s", out)
	}
}

func TestDeadlineWritesUnhealthyReport(t *testing.T) {
	withoutCI(t)
	src := `version: 1
checks:
  slow: {type: exec, shell: 'sleep 3', allow_failure: true}
  next: {type: exec, shell: 'exit 0', depends_on: [slow]}
`
	code, out, stderr := run(t, src, "-c", "-", "--deadline", "100ms", "--quiet", "-o", "json=-")
	var report struct {
		ExitCode int `json:"exit_code"`
		Checks   []struct{ Status, Message string }
	}
	if code != 1 || json.Unmarshal([]byte(out), &report) != nil || report.ExitCode != code || len(report.Checks) != 2 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, stderr)
	}
	if report.Checks[0].Status != "failed" || report.Checks[0].Message != "run deadline exceeded" || report.Checks[1].Status != "skipped" {
		t.Fatalf("unexpected deadline results: %s", out)
	}
}

func TestValidateJSON(t *testing.T) {
	code, out, _ := run(t, "version: 1\nchecks: {a: {type: cpu, timeout: 5}}", "validate", "-c", "-", "--format", "json")
	if code != 2 || !strings.Contains(out, `"line": 2`) || !strings.Contains(out, "needs a unit") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestCheckOneLiner(t *testing.T) {
	withoutCI(t)
	if code, out, _ := run(t, "", "check", "exec", "exit 3", "--set", "expect.exit=3", "--no-color"); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, errOut := run(t, "", "check", "exec", "true", "--set", "expect.exitt=3"); code != 2 || !strings.Contains(errOut, `did you mean "exit"`) {
		t.Fatalf("%d %s", code, errOut)
	}
	if code, _, _ := run(t, "", "check", "cpu", "x"); code != 2 {
		t.Fatalf("positional for cpu accepted: %d", code)
	}
}

func TestInitTemplateIsValid(t *testing.T) {
	if _, err := config.Load("init", []byte(docs.InitTemplate()), config.Options{}); err != nil {
		t.Fatal(err)
	}
	// Commented examples must be valid once uncommented.
	var keep []string
	for _, l := range strings.Split(docs.InitTemplate(), "\n") {
		switch {
		case strings.HasPrefix(l, "  # ") && strings.HasSuffix(l, "-example:"):
			keep = append(keep, "  "+l[4:])
		case strings.HasPrefix(l, "  #   "):
			keep = append(keep, "    "+l[6:])
		default:
			keep = append(keep, l)
		}
	}
	if _, err := config.Load("init", []byte(strings.Join(keep, "\n")), config.Options{}); err != nil {
		t.Fatalf("uncommented template invalid: %v", err)
	}
}

// TestGeneratedFilesUpToDate fails when docs/ or schema/ are stale.
// Regenerate with: go run ./cmd/medic gen-docs .
func TestGeneratedFilesUpToDate(t *testing.T) {
	root := filepath.Join("..", "..")
	want := map[string]string{
		"docs/config.md":           docs.ConfigMarkdown(),
		"schema/medic.schema.json": string(docs.MarshalSchema(docs.ConfigSchema())),
	}
	for _, typ := range check.Types() {
		want["docs/checks/"+typ.Name+".md"] = "<!-- Generated by `medic gen-docs`. Do not edit. -->\n\n" + docs.TypeMarkdown(typ)
	}
	for p, w := range want {
		got, err := os.ReadFile(filepath.Join(root, p))
		if err != nil || string(got) != w {
			t.Errorf("%s is stale; run: go run ./cmd/medic gen-docs .", p)
		}
	}
}
