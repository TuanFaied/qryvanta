package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/session"
)

func historyCmd(t *testing.T, opts app.Options, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := cmdHistory(context.Background(), args, opts, &out)
	code = exitCode(err, &bytes.Buffer{}, &errOut)
	return out.String(), errOut.String(), code
}

func TestHistoryRecordsCLIRuns(t *testing.T) {
	opts := runSetup(t, ordersRunner(), connection.AccessReadOnly)
	if _, errOut, code := runCmd(t, opts, "--query", "SELECT OrderID, Customer FROM dbo.Orders"); code != 0 {
		t.Fatalf("run: exit %d %s", code, errOut)
	}
	if _, errOut, code := runCmd(t, opts, "--no-history", "--query", "SELECT 'not recorded'"); code != 0 {
		t.Fatalf("run --no-history: exit %d %s", code, errOut)
	}

	out, errOut, code := historyCmd(t, opts, "list", "--format", "json")
	if code != 0 {
		t.Fatalf("list: exit %d %s", code, errOut)
	}
	var list struct {
		Version  int                     `json:"version"`
		Sessions []session.SessionRecord `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	if list.Version != 1 || len(list.Sessions) != 1 || list.Sessions[0].SQL != "SELECT OrderID, Customer FROM dbo.Orders" ||
		list.Sessions[0].ConnectionName != "Fixture" || list.Sessions[0].Rows != 3 {
		t.Fatalf("list = %+v", list)
	}
	id := list.Sessions[0].ID

	out, _, code = historyCmd(t, opts, "list", "--search", "orders")
	if code != 0 || !strings.Contains(out, id) || !strings.Contains(out, "SELECT OrderID, Customer FROM dbo.Orders") {
		t.Fatalf("list text: exit %d\n%s", code, out)
	}
	if out, _, _ := historyCmd(t, opts, "list", "--search", "nothing like this"); strings.TrimSpace(out) != "No sessions." {
		t.Fatalf("empty list: %q", out)
	}

	out, _, code = historyCmd(t, opts, "show", id)
	for _, want := range []string{"Run " + id, "SELECT OrderID, Customer FROM dbo.Orders", "Run 1: ", "3 row(s)", "read-only"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("show does not contain %q (exit %d):\n%s", want, code, out)
		}
	}
	out, _, code = historyCmd(t, opts, "show", "--format", "json", id)
	var detail session.Detail
	if code != 0 || json.Unmarshal([]byte(out), &detail) != nil || len(detail.Runs) != 1 || detail.Runs[0].Rows != 3 {
		t.Fatalf("show json: exit %d\n%s", code, out)
	}

	if out, _, code := historyCmd(t, opts, "delete", id); code != 0 || !strings.Contains(out, "Deleted session "+id) {
		t.Fatalf("delete: exit %d %s", code, out)
	}
	if _, errOut, code := historyCmd(t, opts, "show", id); code != 1 || !strings.Contains(errOut, "no session "+id) {
		t.Fatalf("show deleted: exit %d %s", code, errOut)
	}
	if _, errOut, code := historyCmd(t, opts, "delete", id); code != 1 || !strings.Contains(errOut, "no session") {
		t.Fatalf("delete twice: exit %d %s", code, errOut)
	}
}

func TestHistoryUsageErrors(t *testing.T) {
	opts := runSetup(t, ordersRunner(), connection.AccessReadOnly)
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "history needs list, show or delete"},
		{[]string{"rewind"}, `unknown history command "rewind"`},
		{[]string{"show"}, "a session ID is required"},
		{[]string{"show", "a", "b"}, `unexpected argument "b"`},
		{[]string{"delete"}, "history delete takes one session ID"},
		{[]string{"list", "--kind", "probe"}, "--kind must be run or debug"},
		{[]string{"list", "--from", "yesterday"}, "dates are YYYY-MM-DD"},
		{[]string{"list", "--format", "csv"}, "--format must be text or json"},
	} {
		if _, errOut, code := historyCmd(t, opts, c.args...); code != 2 || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d, stderr %q; want 2 and %q", c.args, code, errOut, c.want)
		}
	}
}

func TestHistoryWhenTurnedOff(t *testing.T) {
	opts := runSetup(t, ordersRunner(), connection.AccessReadOnly)
	core, err := app.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config()
	cfg.History.Enabled = false
	if err := core.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	_ = core.Close()
	if _, errOut, code := runCmd(t, opts, "--query", "SELECT 1"); code != 0 {
		t.Fatalf("runs still work without history: exit %d %s", code, errOut)
	}
	if _, errOut, code := historyCmd(t, opts, "list"); code != 1 || !strings.Contains(errOut, "history is turned off") {
		t.Fatalf("list: exit %d %s", code, errOut)
	}
}
