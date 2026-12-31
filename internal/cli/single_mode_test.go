package cli

import (
	"strings"
	"testing"
)

// isolateFromUserConfig moves the test into an empty directory: ParseArgs reads
// rf.yml from the working directory, so a developer's own config would
// otherwise override the defaults these assertions expect.
func isolateFromUserConfig(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
}

// The single-command mode keeps every global flag out of the command text: a
// leading "-" made the lexer report "expected command, got -" and the command
// never ran.
func TestParseArgsCommandModeStripsGlobalFlags(t *testing.T) {
	isolateFromUserConfig(t)
	cases := []struct {
		args   []string
		format OutputFormat
	}{
		{[]string{"ws", "ls"}, OutputFormatPlain},
		{[]string{"-o", "json", "ws", "ls"}, OutputFormatJSON},
		{[]string{"ws", "ls", "-o", "json"}, OutputFormatJSON},
		{[]string{"-o", "table", "--verbose", "ws", "new", "docs"}, OutputFormatTable},
	}
	for _, tc := range cases {
		cfg, err := ParseArgs(tc.args)
		if err != nil {
			t.Errorf("%v: ParseArgs: %v", tc.args, err)
			continue
		}
		if cfg.CLIMode != CommandMode {
			t.Errorf("%v: mode = %q, want %q", tc.args, cfg.CLIMode, CommandMode)
		}
		if cfg.OutputFormat != tc.format {
			t.Errorf("%v: format = %q, want %q", tc.args, cfg.OutputFormat, tc.format)
		}
		if cfg.Command == nil {
			t.Errorf("%v: no command", tc.args)
			continue
		}
		if strings.Contains(*cfg.Command, "-") {
			t.Errorf("%v: command %q still carries a flag", tc.args, *cfg.Command)
		}
		if _, err := NewParser(*cfg.Command).Parse(CommandMode); err != nil {
			t.Errorf("%v: parse %q: %v", tc.args, *cfg.Command, err)
		}
	}
}

// Every single-mode command the parser produces must reach a handler: a type
// the dispatch switch does not know fails with "single command mode: <type>".
func TestSingleCommandDispatchCoversParserTypes(t *testing.T) {
	statements := []string{
		"ws ls", "ws cat f", "ws search q", "ws find q", "ws",
		"ws use docs", "ws new docs", "ws delete docs", "ws save hi",
	}
	for _, stmt := range statements {
		cmd, err := NewParser(stmt).Parse(CommandMode)
		if err != nil {
			t.Errorf("%q: %v", stmt, err)
			continue
		}
		c := &CLI{Config: &CommandLineConfig{OutputFormat: OutputFormatPlain}}
		if _, err := c.ExecuteSingleCommand(1, cmd); err != nil && strings.Contains(err.Error(), "single command mode") {
			t.Errorf("%q (%s): %v", stmt, cmd.Type, err)
		}
	}
}

// The workspace show and delete handlers are stubs: they must fail with an
// error so a script sees a non-zero exit status instead of a silent success.
func TestSingleWorkspaceStubsReturnErrors(t *testing.T) {
	for _, stmt := range []string{"ws", "ws delete docs"} {
		cmd, err := NewParser(stmt).Parse(CommandMode)
		if err != nil {
			t.Fatalf("%q: %v", stmt, err)
		}
		c := &CLI{Config: &CommandLineConfig{OutputFormat: OutputFormatPlain}}
		if _, err := c.ExecuteSingleCommand(1, cmd); err == nil {
			t.Errorf("%q (%s): err = nil, want an error", stmt, cmd.Type)
		}
	}
}

// Credential-bearing statements must stay out of the history file.
func TestRecordsInHistoryExcludesCredentials(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"ws ls", true},
		{"ls datasets", true},
		{"LOGIN USER 'alice@example.com'", false},
		{"login user 'alice@example.com'", false},
		{"LOGIN USER 'alice@example.com' PASSWORD 'secret'", false},
		{"CREATE USER 'alice' AS 'nick' PASSWORD 'secret'", false},
		{"ALTER USER PASSWORD 'alice' 'secret'", false},
		{"\\q", false},
	}
	for _, tc := range cases {
		if got := recordsInHistory(tc.input); got != tc.want {
			t.Errorf("recordsInHistory(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

// A valueless -o must be rejected in API mode too instead of swallowing the
// following flag as the output format.
func TestParseArgsAPIModeRejectsValuelessOutput(t *testing.T) {
	isolateFromUserConfig(t)
	if _, err := ParseArgs([]string{"--api", "-o", "-h", "127.0.0.1:9380", "ls"}); err == nil {
		t.Fatal("valueless -o followed by -h was accepted")
	}
	cfg, err := ParseArgs([]string{"--api", "-o", "json", "ping"})
	if err != nil {
		t.Fatalf("valid -o json rejected: %v", err)
	}
	if cfg.OutputFormat != OutputFormatJSON {
		t.Fatalf("format = %q, want %q", cfg.OutputFormat, OutputFormatJSON)
	}
}

// The connection flags configure the API client instead of joining the
// command text, and without a command the CLI stays interactive.
// Single-command mode takes its connection settings from rf.yml alone, so the
// connection and config flags are rejected instead of configuring the client
// or landing in the command text.
func TestParseArgsCommandModeRejectsConnectionFlags(t *testing.T) {
	isolateFromUserConfig(t)
	flags := [][]string{
		{"-h", "10.1.2.3:9380"},
		{"--host", "10.1.2.3:9380"},
		{"-t", "secret"},
		{"--token", "secret"},
		{"-u", "alice"},
		{"--user", "alice"},
		{"-p", "pw"},
		{"--password", "pw"},
		{"-f", "other.yml"},
		{"--config", "other.yml"},
		{"-k", "key.pem"},
		{"--key", "key.pem"},
	}
	for _, flag := range flags {
		args := append(append([]string{}, flag...), "ws", "ls")
		_, err := ParseArgs(args)
		if err == nil || !strings.Contains(err.Error(), "rf.yml") {
			t.Errorf("%v: err = %v, want a rejection naming rf.yml", args, err)
		}
	}
}

// Without the connection flags the client keeps the rf.yml defaults, and the
// command text still loses the output switches.
func TestParseArgsCommandModeUsesConfigDefaults(t *testing.T) {
	isolateFromUserConfig(t)
	cfg, err := ParseArgs([]string{"ws", "ls"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Command == nil || *cfg.Command != "ws ls" {
		t.Fatalf("command = %v, want %q", cfg.Command, "ws ls")
	}
	api := cfg.APIClientConfig.APIServerMap[cfg.APIClientConfig.CurrentAPIServer]
	if api.IP != "127.0.0.1" || api.Port != 9380 {
		t.Errorf("host = %s:%d, want the rf.yml defaults 127.0.0.1:9380", api.IP, api.Port)
	}
}

// Once a command word starts the command, every later token belongs to the
// command grammar, which has its own flags: "search -h" prints the search
// options, so a flag-looking token there is not a connection flag to reject.
func TestParseArgsCommandModeKeepsCommandFlags(t *testing.T) {
	isolateFromUserConfig(t)
	cfg, err := ParseArgs([]string{"search", "-h"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Command == nil || *cfg.Command != "search -h" {
		t.Fatalf("command = %v, want %q", cfg.Command, "search -h")
	}
	if _, err := NewParser(*cfg.Command).Parse(CommandMode); err != nil {
		t.Fatalf("parse %q: %v", *cfg.Command, err)
	}
}

// The default prompt advertises LOGIN in its help text, so the line must parse
// and reach a handler instead of failing as an unknown command.
func TestParseSingleLoginUser(t *testing.T) {
	cases := []struct {
		stmt     string
		email    string
		password string
	}{
		{"LOGIN USER 'alice@example.com'", "alice@example.com", ""},
		{"LOGIN USER 'alice@example.com';", "alice@example.com", ""},
	}
	for _, tc := range cases {
		cmd, err := NewParser(tc.stmt).Parse(CommandMode)
		if err != nil {
			t.Errorf("%q: %v", tc.stmt, err)
			continue
		}
		if cmd.Type != "single_login_user" {
			t.Errorf("%q: type = %q, want single_login_user", tc.stmt, cmd.Type)
		}
		if email, _ := cmd.Params["email"].(string); email != tc.email {
			t.Errorf("%q: email = %q, want %q", tc.stmt, email, tc.email)
		}
		if password, _ := cmd.Params["password"].(string); password != tc.password {
			t.Errorf("%q: password = %q, want %q", tc.stmt, password, tc.password)
		}
	}
}

// The parsed login must be dispatched, not fall through to "single command
// mode: <type>". The handler then stops at the password prompt, which cannot
// be answered from a test's stdin, so only the dispatch error is checked.
func TestSingleLoginUserReachesItsHandler(t *testing.T) {
	cmd, err := NewParser("LOGIN USER 'alice@example.com'").Parse(CommandMode)
	if err != nil {
		t.Fatal(err)
	}
	c := &CLI{Config: &CommandLineConfig{OutputFormat: OutputFormatPlain}}
	if _, err := c.ExecuteSingleCommand(1, cmd); err != nil && strings.Contains(err.Error(), "single command mode") {
		t.Fatalf("login is not dispatched: %v", err)
	}
}

// A password given on the command line must be used rather than discarded for
// a prompt. The credential path is covered in auth_prepare_test.go, where a
// fixture can observe the login request.

// A reserved word is a valid unquoted one-word question: "retrieve find" must
// ask "find", not fail, while ON keeps its grammar role before the dataset
// clause.
func TestParseAPIRetrieveBareKeywordQuestion(t *testing.T) {
	for _, question := range []string{"hello", "find", "ws", "new", "list", "save", "by", "date", "group", "groups", "features", "deploy"} {
		cmd, err := NewParser(`retrieve ` + question + ` on datasets "kb"`).Parse(APIMode)
		if err != nil {
			t.Errorf("question %q: %v", question, err)
			continue
		}
		if cmd == nil || cmd.Type != "search_on_datasets" {
			t.Errorf("question %q: cmd = %+v", question, cmd)
			continue
		}
		if got := cmd.Params["question"]; got != question {
			t.Errorf("question %q: got %v", question, got)
		}
	}
	if _, err := NewParser(`retrieve on datasets "kb"`).Parse(APIMode); err == nil {
		t.Fatal("a question left empty before ON must not parse")
	}
}

// requireParsedParams parses stmt in mode and asserts the named params hold the
// expected values.
func requireParsedParams(t *testing.T, mode CommandLineMode, stmt string, want map[string]string) {
	t.Helper()
	cmd, err := NewParser(stmt).Parse(mode)
	if err != nil {
		t.Errorf("%q: %v", stmt, err)
		return
	}
	if cmd == nil {
		t.Errorf("%q: no command", stmt)
		return
	}
	for name, value := range want {
		if got := cmd.Params[name]; got != value {
			t.Errorf("%q: %s = %v, want %q", stmt, name, got, value)
		}
	}
}

// Workspace names go through the same lexer, so a name may be a reserved word.
func TestSingleWorkspaceNameMayBeReservedWord(t *testing.T) {
	for _, tc := range []struct {
		stmt  string
		param string
		value string
	}{
		{"ws use new", "workspace", "new"},
		{"ws new ws", "new_workspace", "ws"},
		{"ws delete find", "workspace", "find"},
		{"ws use date", "workspace", "date"},
		{"ws new features", "new_workspace", "features"},
		{"ws delete groups", "workspace", "groups"},
		{"ws use deploy", "workspace", "deploy"},
	} {
		requireParsedParams(t, CommandMode, tc.stmt, map[string]string{tc.param: tc.value})
	}
	if _, err := NewParser(`ws new "docs"`).Parse(CommandMode); err == nil {
		t.Fatal("a quoted string is not a workspace name")
	}
}

// An output switch without a value must not swallow the next token: the
// consumed "-o --host" let the connection flag through the rejection above and
// ran "ws ls" with the default format.
func TestParseArgsCommandModeRejectsOutputWithoutValue(t *testing.T) {
	isolateFromUserConfig(t)
	for _, args := range [][]string{
		{"-o", "--host", "ws", "ls"},
		{"-o"},
		{"ws", "ls", "-o"},
	} {
		if _, err := ParseArgs(args); err == nil || !strings.Contains(err.Error(), "output format") {
			t.Errorf("%v: err = %v, want a missing output format error", args, err)
		}
	}
}

// Every mode that refuses -f must name itself: the syncer branch used to
// report "config is invalid in ingestor mode", which sent users to the wrong
// mode when they tried to point the syncer at another config file.
func TestParseArgsConfigRejectionNamesTheMode(t *testing.T) {
	isolateFromUserConfig(t)
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"--admin", "admin mode"},
		{"--ingestor", "ingestor mode"},
		{"--syncer", "syncer mode"},
		{"--deepdoc", "deepdoc mode"},
	} {
		for _, flag := range []string{"-f", "--config"} {
			_, err := ParseArgs([]string{tc.mode, flag, "other.yml"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s %s: err = %v, want a rejection naming %q", tc.mode, flag, err, tc.want)
			}
		}
	}
}
