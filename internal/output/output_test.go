package output

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/Rogsiel/medic/internal/check"
	"github.com/Rogsiel/medic/internal/runner"
)

type parsedJUnit struct {
	XMLName  xml.Name `xml:"testsuite"`
	Tests    int      `xml:"tests,attr"`
	Failures int      `xml:"failures,attr"`
	Errors   int      `xml:"errors,attr"`
	Skipped  int      `xml:"skipped,attr"`
	Cases    []struct {
		Name      string  `xml:"name,attr"`
		Failure   *xmlMsg `xml:"failure"`
		Error     *xmlMsg `xml:"error"`
		Skipped   *xmlMsg `xml:"skipped"`
		SystemOut string  `xml:"system-out"`
	} `xml:"testcase"`
}

type xmlMsg struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

func fixtureReport() *runner.Report {
	return &runner.Report{
		StartedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Duration:  1500 * time.Millisecond,
		Results: []runner.Result{
			{ID: "ok", Type: "exec", Status: check.Passed, Message: "ok", Duration: 10 * time.Millisecond},
			{ID: "warn", Type: "exec", Status: check.Warning, Message: "allowed failure: exit 1", Target: "exit 1", Remediation: "fix it", Duration: 20 * time.Millisecond},
			{ID: "bad", Type: "exec", Status: check.Failed, Message: "bad", Target: "exit 1", Duration: 30 * time.Millisecond},
			{ID: "boom", Type: "exec", Status: check.Error, Message: "internal error", Duration: 40 * time.Millisecond},
			{ID: "later", Type: "exec", Status: check.Skipped, Message: "dependency bad failed"},
		},
	}
}

func parseJUnit(t *testing.T, format string, meta Meta) parsedJUnit {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, format, fixtureReport(), meta); err != nil {
		t.Fatal(err)
	}
	var j parsedJUnit
	if err := xml.Unmarshal(buf.Bytes(), &j); err != nil {
		t.Fatalf("invalid JUnit XML: %v\n%s", err, buf.String())
	}
	return j
}

func TestJUnitVerdictFollowsEffectivePolicy(t *testing.T) {
	for _, tc := range []struct {
		failOn      string
		failures    int
		warnFails   bool
		warnSummary string
	}{
		{"failure", 1, false, "WARNING: allowed failure: exit 1"},
		{"warning", 2, true, ""},
	} {
		t.Run(tc.failOn, func(t *testing.T) {
			j := parseJUnit(t, "junit", Meta{Version: "test", FailOn: tc.failOn})
			if j.Tests != 5 || j.Failures != tc.failures || j.Errors != 1 || j.Skipped != 1 {
				t.Fatalf("suite counts: %+v", j)
			}
			byName := map[string]int{}
			for i, c := range j.Cases {
				byName[c.Name] = i
			}
			warn := j.Cases[byName["warn"]]
			if tc.warnFails {
				if warn.Failure == nil || warn.Failure.Message != "allowed failure: exit 1" ||
					!strings.Contains(warn.Failure.Text, "fix it") || warn.SystemOut != "" {
					t.Fatalf("strict warning case: %+v", warn)
				}
			} else if warn.Failure != nil || warn.SystemOut != tc.warnSummary {
				t.Fatalf("default warning case: %+v", warn)
			}
			if c := j.Cases[byName["ok"]]; c.Failure != nil || c.Error != nil || c.Skipped != nil || c.SystemOut != "" {
				t.Fatalf("passed case: %+v", c)
			}
			if c := j.Cases[byName["bad"]]; c.Failure == nil || c.Failure.Message != "bad" {
				t.Fatalf("failed case: %+v", c)
			}
			if c := j.Cases[byName["boom"]]; c.Error == nil || c.Error.Message != "internal error" {
				t.Fatalf("error case: %+v", c)
			}
			if c := j.Cases[byName["later"]]; c.Skipped == nil || c.Skipped.Message != "dependency bad failed" {
				t.Fatalf("skipped case: %+v", c)
			}
		})
	}
}

func TestJSONKeepsWarningStatusUnderBothPolicies(t *testing.T) {
	rep := &runner.Report{
		StartedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Duration:  time.Second,
		Results: []runner.Result{
			{ID: "ok", Type: "exec", Status: check.Passed, Message: "ok"},
			{ID: "warn", Type: "exec", Status: check.Warning, Message: "allowed failure: exit 1"},
		},
	}
	for _, tc := range []struct {
		failOn   string
		exitCode int
	}{
		{"failure", 0},
		{"warning", 1},
	} {
		t.Run(tc.failOn, func(t *testing.T) {
			var buf bytes.Buffer
			if err := JSON(&buf, rep, Meta{Version: "test", FailOn: tc.failOn}); err != nil {
				t.Fatal(err)
			}
			var rep struct {
				FailOn   string `json:"fail_on"`
				ExitCode int    `json:"exit_code"`
				Summary  struct {
					Warning int `json:"warning"`
				} `json:"summary"`
				Checks []struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"checks"`
			}
			if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
				t.Fatal(err)
			}
			if rep.FailOn != tc.failOn || rep.ExitCode != tc.exitCode || rep.Summary.Warning != 1 {
				t.Fatalf("report: %+v", rep)
			}
			found := false
			for _, c := range rep.Checks {
				if c.ID == "warn" {
					found = c.Status == "warning"
				}
			}
			if !found {
				t.Fatalf("warning status lost: %s", buf.String())
			}
		})
	}
}
