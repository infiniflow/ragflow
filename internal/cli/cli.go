//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"ragflow/internal/common"

	//"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/peterh/liner"
	"gopkg.in/yaml.v3"

	"ragflow/internal/cli/filesystem"
)

type APIServerConfig struct {
	Name         string  `yaml:"name"`
	Host         string  `yaml:"host"`
	UserName     *string `yaml:"user_name"`
	UserPassword *string `yaml:"password"`
	APIKey       *string `yaml:"api_key"`
	KeyFile      *string `yaml:"key_file"`
	IP           string
	Port         int
}

// ConfigFile represents the rf.yml configuration file structure
type ConfigFile struct {
	Host         string                      `yaml:"host"`      // default API server host
	APIKey       string                      `yaml:"api_key"`   // default API server api key
	UserName     string                      `yaml:"user_name"` // default API server user name
	Password     string                      `yaml:"password"`  // default API server password
	APIServerMap map[string]*APIServerConfig `yaml:"api_servers"`
}

// OutputFormat represents the output format type
type OutputFormat string

const (
	OutputFormatTable OutputFormat = "table" // Table format with borders
	OutputFormatPlain OutputFormat = "plain" // Plain text, space-separated (no borders)
	OutputFormatJSON  OutputFormat = "json"  // JSON format (reserved for future use)
	OutputFormatCSV   OutputFormat = "csv"   // RFC 4180 CSV
)

type CommandLineMode string

const (
	CommandMode             CommandLineMode = "command"
	APIMode                 CommandLineMode = "api"
	AdminMode               CommandLineMode = "admin"
	IngestorMode            CommandLineMode = "ingestor" // If we want to access ingestor
	SyncerMode              CommandLineMode = "syncer"   // If we want to access syncer
	ChatterMode             CommandLineMode = "chatter"  // If we want to access chatter
	DeepDocMode             CommandLineMode = "deepdoc"  // If we want to access deepdoc
	DefaultAPIServer                        = "default"
	DefaultIngestorServer                   = "default"
	DefaultFileSyncerServer                 = "default"
	DefaultDeepDocServer                    = "default"
)

type CommandLineConfig struct {
	CLIMode                CommandLineMode
	AdminClientConfig      *AdminModeConfig
	APIClientConfig        *APIModeConfig
	IngestorClientConfig   *IngestorModeConfig
	FileSyncerClientConfig *FileSyncerModeConfig
	DeepDocClientConfig    *DeepDocModeConfig
	ShowHelp               bool
	Verbose                bool
	Interactive            bool
	OutputFormat           OutputFormat
	ShowVersion            bool
	Command                *string
}

type AdminModeConfig struct {
	AdminHost     string
	AdminPort     int
	AdminName     *string
	AdminPassword *string
	KeyFile       *string
	//AdminCommand  *string
}

type APIModeConfig struct {
	CurrentAPIServer string
	APIServerMap     map[string]*APIServerConfig
}

type IngestorServerConfig struct {
	IngestorHost  string
	IngestorPort  int
	AdminName     *string
	AdminPassword *string
}

type IngestorModeConfig struct {
	CurrentIngestorServer string
	IngestorServerMap     map[string]*IngestorServerConfig
}

type FileSyncerServerConfig struct {
	SyncerHost    string
	SyncerPort    int
	AdminName     *string
	AdminPassword *string
}

type FileSyncerModeConfig struct {
	CurrentFileSyncerServer string
	SyncerServerMap         map[string]*FileSyncerServerConfig
}

type DeepDocServerConfig struct {
	DeepDocHost   string
	DeepDocPort   int
	AdminName     *string
	AdminPassword *string
}

type DeepDocModeConfig struct {
	CurrentDeepDocServer string
	DeepDocServerMap     map[string]*DeepDocServerConfig
}

func (c *CommandLineConfig) Print() {
	b, err := json.MarshalIndent(c, "", "  ")
	if err == nil {
		fmt.Println(string(b))
	}
}

func ReadAPIServerConfig(defaultApiServerConfig *APIServerConfig, configFile string) (*APIModeConfig, error) {
	var config ConfigFile
	data, err := os.ReadFile(configFile)
	if err == nil {
		if err = yaml.Unmarshal(data, &config); err != nil {
			return nil, fmt.Errorf("failed to parse rf.yml: %w", err)
		}
		if config.Host != "" {
			var h string
			var port int
			h, port, err = parseHostPort(config.Host)
			if err != nil {
				return nil, fmt.Errorf("invalid host in config file: %w", err)
			}
			if defaultApiServerConfig.IP == "" {
				defaultApiServerConfig.IP = h
			}
			if defaultApiServerConfig.Port == 0 {
				defaultApiServerConfig.Port = port
			}
		}
		if config.UserName != "" {
			if defaultApiServerConfig.UserName == nil {
				defaultApiServerConfig.UserName = &config.UserName
			}
		}
		if config.Password != "" {
			if defaultApiServerConfig.UserPassword == nil {
				defaultApiServerConfig.UserPassword = &config.Password
			}
		}
		if config.APIKey != "" {
			if defaultApiServerConfig.APIKey == nil {
				defaultApiServerConfig.APIKey = &config.APIKey
			}
		}
	} else {
		if configFile == "rf.yml" && os.IsNotExist(err) {
		} else {
			return nil, fmt.Errorf("failed to read %s: %w", configFile, err)
		}
	}

	applyDesktopDaemonEndpoint(defaultApiServerConfig)
	if defaultApiServerConfig.IP == "" {
		defaultApiServerConfig.IP = "127.0.0.1"
	}
	if defaultApiServerConfig.Port == 0 {
		defaultApiServerConfig.Port = 9380
	}

	APIClientConfig := &APIModeConfig{}

	APIClientConfig.APIServerMap = config.APIServerMap
	if APIClientConfig.APIServerMap == nil {
		APIClientConfig.APIServerMap = make(map[string]*APIServerConfig)
	}
	if APIClientConfig.APIServerMap[DefaultAPIServer] != nil {
		return nil, fmt.Errorf("'Default' API server config should be in api_servers")
	}
	APIClientConfig.APIServerMap[DefaultAPIServer] = defaultApiServerConfig
	APIClientConfig.CurrentAPIServer = DefaultAPIServer

	return APIClientConfig, nil
}

var Arguments *CommandLineConfig

func ParseArgs(args []string) (*CommandLineConfig, error) {
	commandLineConfig := &CommandLineConfig{
		CLIMode:           CommandMode,
		AdminClientConfig: nil,
		ShowHelp:          false,
		ShowVersion:       false,
		Verbose:           false,
		Interactive:       false,
		OutputFormat:      OutputFormatPlain,
		Command:           nil,
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]

		switch arg {
		case "-o", "--output":
			// Parse output format
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				format := args[i+1]
				switch format {
				case "plain":
					commandLineConfig.OutputFormat = OutputFormatPlain
				case "json":
					commandLineConfig.OutputFormat = OutputFormatJSON
				case "csv":
					commandLineConfig.OutputFormat = OutputFormatCSV
				default:
					commandLineConfig.OutputFormat = OutputFormatTable
				}
				i++
			}
		case "-v", "--verbose":
			commandLineConfig.Verbose = true
		case "--api":
			commandLineConfig.CLIMode = APIMode
			commandLineConfig.Interactive = true
			commandLineConfig.OutputFormat = OutputFormatTable
		case "--admin":
			commandLineConfig.CLIMode = AdminMode
			commandLineConfig.Interactive = true
			commandLineConfig.OutputFormat = OutputFormatTable
		case "--ingestor":
			commandLineConfig.CLIMode = IngestorMode
			commandLineConfig.Interactive = true
			commandLineConfig.OutputFormat = OutputFormatTable
		case "--chatter":
			commandLineConfig.CLIMode = ChatterMode
			commandLineConfig.Interactive = true
			commandLineConfig.OutputFormat = OutputFormatTable
		case "--syncer":
			commandLineConfig.CLIMode = SyncerMode
			commandLineConfig.Interactive = true
			commandLineConfig.OutputFormat = OutputFormatTable
		case "--deepdoc":
			commandLineConfig.CLIMode = DeepDocMode
			commandLineConfig.Interactive = true
			commandLineConfig.OutputFormat = OutputFormatTable
		case "--help", "-help":
			commandLineConfig.ShowHelp = true
		case "--version", "-V":
			commandLineConfig.ShowVersion = true
		default:
			if !strings.HasPrefix(arg, "-") {
				commandLineConfig.Interactive = false
			}
		}
	}

	var commandArgs []string

	switch commandLineConfig.CLIMode {
	case CommandMode:
		defaultApiServerConfig := &APIServerConfig{}
		_, positional, err := parseConnectionFlags(args, singleCommandFlagPolicy)
		if err != nil {
			return nil, err
		}
		commandArgs = positional

		APIClientConfig, err := ReadAPIServerConfig(defaultApiServerConfig, "rf.yml")
		if err != nil {
			return nil, err
		}

		commandLineConfig.APIClientConfig = APIClientConfig
	case APIMode:
		defaultApiServerConfig := &APIServerConfig{}
		flags, positional, err := parseConnectionFlags(args, apiFlagPolicy)
		if err != nil {
			return nil, err
		}
		commandArgs = positional
		flags.apply(&defaultApiServerConfig.IP, &defaultApiServerConfig.Port, &defaultApiServerConfig.UserName, &defaultApiServerConfig.UserPassword)
		if flags.apiKey != nil {
			defaultApiServerConfig.APIKey = flags.apiKey
		}
		if flags.keyFile != nil {
			defaultApiServerConfig.KeyFile = flags.keyFile
		}
		configFile := "rf.yml"
		if flags.configFile != "" {
			configFile = flags.configFile
			if !filepath.IsAbs(configFile) {
				if absPath, err := filepath.Abs(configFile); err == nil {
					configFile = absPath
				}
			}
		}

		APIClientConfig, err := ReadAPIServerConfig(defaultApiServerConfig, configFile)
		if err != nil {
			return nil, err
		}

		commandLineConfig.APIClientConfig = APIClientConfig
	case AdminMode:
		AdminConfig := &AdminModeConfig{
			AdminHost: "127.0.0.1",
			AdminPort: 9381,
		}
		flags, positional, err := parseConnectionFlags(args, adminFlagPolicy)
		if err != nil {
			return nil, err
		}
		commandArgs = positional
		flags.apply(&AdminConfig.AdminHost, &AdminConfig.AdminPort, &AdminConfig.AdminName, &AdminConfig.AdminPassword)
		if flags.keyFile != nil {
			AdminConfig.KeyFile = flags.keyFile
		}
		commandLineConfig.AdminClientConfig = AdminConfig
	case IngestorMode:
		IngestorConfig := &IngestorServerConfig{
			IngestorHost: "127.0.0.1",
			IngestorPort: 9383,
		}
		flags, positional, err := parseConnectionFlags(args, ingestorFlagPolicy)
		if err != nil {
			return nil, err
		}
		commandArgs = positional
		flags.apply(&IngestorConfig.IngestorHost, &IngestorConfig.IngestorPort, &IngestorConfig.AdminName, &IngestorConfig.AdminPassword)
		commandLineConfig.IngestorClientConfig = &IngestorModeConfig{
			CurrentIngestorServer: DefaultIngestorServer,
			IngestorServerMap:     map[string]*IngestorServerConfig{DefaultIngestorServer: IngestorConfig},
		}
	case SyncerMode:
		SyncerConfig := &FileSyncerServerConfig{
			SyncerHost: "127.0.0.1",
			SyncerPort: 9384,
		}
		flags, positional, err := parseConnectionFlags(args, syncerFlagPolicy)
		if err != nil {
			return nil, err
		}
		commandArgs = positional
		flags.apply(&SyncerConfig.SyncerHost, &SyncerConfig.SyncerPort, &SyncerConfig.AdminName, &SyncerConfig.AdminPassword)
		commandLineConfig.FileSyncerClientConfig = &FileSyncerModeConfig{
			CurrentFileSyncerServer: DefaultFileSyncerServer,
			SyncerServerMap:         map[string]*FileSyncerServerConfig{DefaultFileSyncerServer: SyncerConfig},
		}
	case DeepDocMode:
		DeepDocConfig := &DeepDocServerConfig{
			DeepDocHost: "127.0.0.1",
			DeepDocPort: 9388,
		}
		flags, positional, err := parseConnectionFlags(args, deepDocFlagPolicy)
		if err != nil {
			return nil, err
		}
		commandArgs = positional
		flags.apply(&DeepDocConfig.DeepDocHost, &DeepDocConfig.DeepDocPort, &DeepDocConfig.AdminName, &DeepDocConfig.AdminPassword)
		commandLineConfig.DeepDocClientConfig = &DeepDocModeConfig{
			CurrentDeepDocServer: DefaultDeepDocServer,
			DeepDocServerMap:     map[string]*DeepDocServerConfig{DefaultDeepDocServer: DeepDocConfig},
		}
	default:
		return nil, fmt.Errorf("invalid mode: %s", commandLineConfig.CLIMode)
	}

	commandArgsLen := len(commandArgs)
	if commandArgsLen > 0 {
		if commandArgsLen == 1 {
			commandLineConfig.Command = &commandArgs[0]
		} else {
			ApiCommand := strings.Join(commandArgs, " ")
			commandLineConfig.Command = &ApiCommand
		}
	}

	return commandLineConfig, nil
}

// connectionFlagKind names the setting a connection flag carries, so one
// parser can serve every -h/--host style alias in every mode.
type connectionFlagKind int

const (
	flagHost connectionFlagKind = iota
	flagUser
	flagPassword
	flagAPIKey
	flagKeyFile
	flagConfig
)

var connectionFlagKinds = map[string]connectionFlagKind{
	"-h": flagHost, "--host": flagHost,
	"-u": flagUser, "--user": flagUser,
	"-p": flagPassword, "--password": flagPassword,
	"-t": flagAPIKey, "--token": flagAPIKey,
	"-k": flagKeyFile, "--key": flagKeyFile,
	"-f": flagConfig, "--config": flagConfig,
}

// connectionFlags holds the connection flags every mode shares, independent of
// the mode-specific config struct they are copied into.
type connectionFlags struct {
	host       string
	port       int
	hasHost    bool
	user       *string
	password   *string
	apiKey     *string
	keyFile    *string
	configFile string
}

// apply copies the parsed host and account settings into a mode config.
func (f connectionFlags) apply(host *string, port *int, user, password **string) {
	if f.hasHost {
		*host = f.host
		*port = f.port
	}
	if f.user != nil {
		*user = f.user
	}
	if f.password != nil {
		*password = f.password
	}
}

// connectionFlagPolicy states which connection flags a mode accepts and how it
// refuses the ones it does not take. A flag in neither map is ignored, which
// is how every mode already treated flags it does not define. A mode that
// rejects flags after the command word keeps rejecting them there, so a
// scripted line cannot smuggle a connection flag past the command.
type connectionFlagPolicy struct {
	accepts             map[connectionFlagKind]bool
	rejects             map[string]string
	strictOutput        bool
	rejectsAfterCommand bool
}

func acceptsConnectionFlags(kinds ...connectionFlagKind) map[connectionFlagKind]bool {
	accepts := make(map[connectionFlagKind]bool, len(kinds))
	for _, kind := range kinds {
		accepts[kind] = true
	}
	return accepts
}

func rejectFlags(message string, names ...string) map[string]string {
	rejects := make(map[string]string, len(names))
	for _, name := range names {
		rejects[name] = message
	}
	return rejects
}

func joinRejections(parts ...map[string]string) map[string]string {
	joined := make(map[string]string)
	for _, part := range parts {
		for name, message := range part {
			joined[name] = message
		}
	}
	return joined
}

func rejectAllConnectionFlags(message string) map[string]string {
	names := make([]string, 0, len(connectionFlagKinds))
	for name := range connectionFlagKinds {
		names = append(names, name)
	}
	return rejectFlags(message, names...)
}

var apiFlagPolicy = connectionFlagPolicy{
	accepts:             acceptsConnectionFlags(flagHost, flagUser, flagPassword, flagAPIKey, flagKeyFile, flagConfig),
	rejects:             rejectFlags("unexpected parameter: %s", "--admin", "--ingestor", "--syncer", "--chatter"),
	strictOutput:        true,
	rejectsAfterCommand: true,
}

var adminFlagPolicy = connectionFlagPolicy{
	accepts: acceptsConnectionFlags(flagHost, flagUser, flagPassword, flagKeyFile),
	rejects: joinRejections(
		rejectFlags("token is invalid in admin mode", "-t", "--token"),
		rejectFlags("config is invalid in admin mode", "-f", "--config"),
	),
	rejectsAfterCommand: true,
}

var ingestorFlagPolicy = connectionFlagPolicy{
	accepts: acceptsConnectionFlags(flagHost, flagUser, flagPassword),
	rejects: joinRejections(
		rejectFlags("token is invalid in ingestor mode", "-t", "--token"),
		rejectFlags("config is invalid in ingestor mode", "-f", "--config"),
		rejectFlags("unexpected parameter: %s", "--admin", "--api", "--syncer", "--chatter"),
	),
	rejectsAfterCommand: true,
}

var syncerFlagPolicy = connectionFlagPolicy{
	accepts: acceptsConnectionFlags(flagHost, flagUser, flagPassword),
	rejects: joinRejections(
		rejectFlags("token is invalid in syncer mode", "-t", "--token"),
		rejectFlags("config is invalid in syncer mode", "-f", "--config"),
		rejectFlags("unexpected parameter: %s", "--admin", "--api", "--chatter"),
	),
	rejectsAfterCommand: true,
}

var deepDocFlagPolicy = connectionFlagPolicy{
	accepts: acceptsConnectionFlags(flagHost, flagUser, flagPassword),
	rejects: joinRejections(
		rejectFlags("token is invalid in deepdoc mode", "-t", "--token"),
		rejectFlags("config is invalid in deepdoc mode", "-f", "--config"),
		rejectFlags("unexpected parameter: %s", "--admin", "--api", "--chatter"),
	),
	rejectsAfterCommand: true,
}

// singleCommandFlagPolicy refuses every connection flag: single-command mode
// reads its settings from rf.yml alone.
var singleCommandFlagPolicy = connectionFlagPolicy{
	rejects:      rejectAllConnectionFlags("single-command mode reads its settings from rf.yml; %s is not accepted"),
	strictOutput: true,
}

// parseConnectionFlags is the single parser for the global and connection flags
// every CLI mode shares. It returns the connection values the mode accepts and
// the positional command words. A connection flag left in the command text
// makes the parser reject the line with "expected command, got -", so flags are
// consumed here; once the first positional word starts the command, every later
// word belongs to the command, even if it looks like a flag.
func parseConnectionFlags(args []string, policy connectionFlagPolicy) (connectionFlags, []string, error) {
	var flags connectionFlags
	var commandArgs []string
	var foundCommand bool

	for i := 0; i < len(args); i++ {
		arg := args[i]

		// Global flags are recognised at any position so they are never
		// mistaken for command words or connection flags.
		handled, err := parseGlobalFlag(args, &i, arg, policy.strictOutput)
		if err != nil {
			return flags, nil, err
		}
		if handled {
			continue
		}
		if !foundCommand || policy.rejectsAfterCommand {
			if message, rejected := policy.rejects[arg]; rejected {
				return flags, nil, errors.New(strings.Replace(message, "%s", arg, 1))
			}
		}
		if foundCommand {
			commandArgs = append(commandArgs, arg)
			continue
		}
		kind, isConnectionFlag := connectionFlagKinds[arg]
		if !isConnectionFlag {
			if !strings.HasPrefix(arg, "-") {
				commandArgs = append(commandArgs, arg)
				foundCommand = true
			}
			continue
		}
		if !policy.accepts[kind] {
			continue
		}
		value, ok := nextFlagValue(args, &i)
		if !ok {
			continue
		}
		if err := flags.set(kind, value); err != nil {
			return flags, nil, err
		}
	}

	return flags, commandArgs, nil
}

// parseGlobalFlag consumes the output and informational switches that every
// mode ignores in its argument list. Only the single-command and API modes
// refuse an output switch without a value; the other modes keep their original
// behaviour of skipping the token that follows.
func parseGlobalFlag(args []string, i *int, arg string, strictOutput bool) (bool, error) {
	switch arg {
	case "-o", "--output":
		if !strictOutput {
			if *i+1 < len(args) {
				*i++
			}
			return true, nil
		}
		if _, ok := nextFlagValue(args, i); !ok {
			return false, fmt.Errorf("%s requires an output format", arg)
		}
		return true, nil
	case "-v", "--verbose", "--help", "-help", "--version", "-V":
		return true, nil
	}
	return false, nil
}

// nextFlagValue consumes the value of a flag when it is present and does not
// itself look like a flag. A missing value leaves the index untouched.
func nextFlagValue(args []string, i *int) (string, bool) {
	if *i+1 >= len(args) || strings.HasPrefix(args[*i+1], "-") {
		return "", false
	}
	*i++
	return args[*i], true
}

// set stores one connection flag value. A host is split into host and port at
// parse time so an invalid value fails the whole command line.
func (f *connectionFlags) set(kind connectionFlagKind, value string) error {
	switch kind {
	case flagHost:
		host, port, err := parseHostPort(value)
		if err != nil {
			return fmt.Errorf("invalid host format: %w", err)
		}
		f.host, f.port, f.hasHost = host, port, true
	case flagUser:
		f.user = &value
	case flagPassword:
		f.password = &value
	case flagAPIKey:
		f.apiKey = &value
	case flagKeyFile:
		f.keyFile = &value
	case flagConfig:
		f.configFile = value
	}
	return nil
}

// parseHostPort parses a host:port string and returns host and port
func parseHostPort(hostPort string) (string, int, error) {
	if hostPort == "" {
		return "", -1, nil
	}

	host, portText, err := net.SplitHostPort(hostPort)
	if err != nil {
		return "", -1, fmt.Errorf("invalid host format, expected host:port, got: %s", hostPort)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return "", -1, fmt.Errorf("invalid port number: %s", portText)
	}

	return host, port, nil
}

// PrintUsage prints the CLI usage information
func PrintUsage() {
	fmt.Println(`RAGFlow CLI Client

Usage: ragflow-cli [options] [command]

Options:
  -h, --host string      RAGFlow service address (host:port, default "127.0.0.1:9380")
  -t, --token string     API token for authentication
  -u, --user string      Username for authentication
  -p, --password string  Password for authentication
  -f, --config string    Path to config file (YAML format)
  -o, --output string    Output format: table, plain, json, csv (search defaults to json)
  -v, --verbose          Enable verbose logging (shows debug info)
  --admin                Run in admin mode
  --help                 Show this help message
  -V, --version          Show version information

Mode:
  --admin                Run in admin mode (prompt: RAGFlow(admin)>)
  Default is user mode (prompt: RAGFlow(user)>).

Authentication:
  You can authenticate using either:
    1. API token: -t or --token
    2. Username and password: -u/--user and -p/--password
  Note: These two methods are mutually exclusive.

Configuration File:
  The CLI reads rf.yml from the current directory when it exists.
  Single-command mode takes the connection settings only from rf.yml: every
  other argument is part of the command, and the connection flags
  (-h/-t/-u/-p/-f/-k) are rejected there. Only API mode takes -f or --config to
  select another file; the admin, ingestor and syncer modes reject it.

  Config file format:
    host: 127.0.0.1:9380
    api_token: your-api-token
    user_name: your-username
    password: your-password

  Note: api_token and user_name/password are mutually exclusive in config file.

Commands:
  SQL commands (use quotes): "LIST USERS", "CREATE USER 'email' 'password'", etc.
  Filesystem commands (no quotes): ls datasets, search "keyword", cat path, etc.
  Skill commands:
    install-skill <space> <path|url> [options]  Install a skill from local path or remote URL
    uninstall-skill <space> <skill-name>         Remove an installed skill
    search skills -q <query> [--space space1]   Search skills in a space
  If no command is provided, CLI runs in interactive mode.`)
}

// HistoryFile returns the path to the history file
func HistoryFile() string {
	return common.GetEnv(common.EnvHome) + "/" + historyFileName
}

const historyFileName = ".ragflow_cli_history"

// CLI represents the command line interface
type CLI struct {
	running bool
	line    *liner.State

	APIServerClientMap        map[string]*HTTPClient
	IngestorServerClientMap   map[string]*HTTPClient
	FileSyncerServerClientMap map[string]*HTTPClient
	DeepDocServerClientMap    map[string]*HTTPClient
	AdminServerClient         *HTTPClient
	PasswordPrompt            PasswordPromptFunc // Function for password input
	ContextEngine             *filesystem.Engine // Context Engine for virtual filesystem
	CurrentModel              *CurrentModel      // Current model configuration
	Config                    *CommandLineConfig
}

func NewCLIWithConfig(commandLineConfig *CommandLineConfig) (*CLI, error) {
	// Create liner first
	line := liner.NewLiner()

	cli := &CLI{
		line:   line,
		Config: commandLineConfig,
	}

	switch commandLineConfig.CLIMode {
	case APIMode, CommandMode:
		apiServerConfig := commandLineConfig.APIClientConfig.APIServerMap[commandLineConfig.APIClientConfig.CurrentAPIServer]
		httpClient := NewHTTPClient()
		httpClient.Host = apiServerConfig.IP
		httpClient.Port = apiServerConfig.Port
		if apiServerConfig.APIKey != nil {
			httpClient.APIKey = apiServerConfig.APIKey
			httpClient.useAPIKey = true
		}
		cli.APIServerClientMap = map[string]*HTTPClient{
			cli.Config.APIClientConfig.CurrentAPIServer: httpClient,
		}
		cli.setFilesystemClient(httpClient)
	case IngestorMode:
		ingestorServerConfig := commandLineConfig.IngestorClientConfig.IngestorServerMap[commandLineConfig.IngestorClientConfig.CurrentIngestorServer]
		httpClient := NewHTTPClient()
		httpClient.Host = ingestorServerConfig.IngestorHost
		httpClient.Port = ingestorServerConfig.IngestorPort

		cli.IngestorServerClientMap = map[string]*HTTPClient{
			cli.Config.IngestorClientConfig.CurrentIngestorServer: httpClient,
		}

	case SyncerMode:
		fileSyncerServerConfig := commandLineConfig.FileSyncerClientConfig.SyncerServerMap[commandLineConfig.FileSyncerClientConfig.CurrentFileSyncerServer]
		httpClient := NewHTTPClient()
		httpClient.Host = fileSyncerServerConfig.SyncerHost
		httpClient.Port = fileSyncerServerConfig.SyncerPort

		cli.FileSyncerServerClientMap = map[string]*HTTPClient{
			cli.Config.FileSyncerClientConfig.CurrentFileSyncerServer: httpClient,
		}

	case DeepDocMode:
		deepDocServerConfig := commandLineConfig.DeepDocClientConfig.DeepDocServerMap[commandLineConfig.DeepDocClientConfig.CurrentDeepDocServer]
		httpClient := NewHTTPClient()
		httpClient.Host = deepDocServerConfig.DeepDocHost
		httpClient.Port = deepDocServerConfig.DeepDocPort

		cli.DeepDocServerClientMap = map[string]*HTTPClient{
			cli.Config.DeepDocClientConfig.CurrentDeepDocServer: httpClient,
		}

	case AdminMode:
		httpClient := NewHTTPClient()
		httpClient.Host = commandLineConfig.AdminClientConfig.AdminHost
		httpClient.Port = commandLineConfig.AdminClientConfig.AdminPort
		cli.AdminServerClient = httpClient
	default:
		return nil, fmt.Errorf("invalid CLI mode: %s", commandLineConfig.CLIMode)
	}

	return cli, nil
}

// configuredLogin returns the account rf.yml configured for the active mode,
// its stored password and, for API-backed modes, the API key that supersedes
// the login.
func (c *CLI) configuredLogin() (name *string, password *string, apiKey *string, err error) {
	switch c.Config.CLIMode {
	case APIMode, CommandMode:
		cfg := c.Config.APIClientConfig.APIServerMap[c.Config.APIClientConfig.CurrentAPIServer]
		return cfg.UserName, cfg.UserPassword, cfg.APIKey, nil
	case AdminMode:
		cfg := c.Config.AdminClientConfig
		return cfg.AdminName, cfg.AdminPassword, nil, nil
	case IngestorMode:
		cfg := c.Config.IngestorClientConfig.IngestorServerMap[c.Config.IngestorClientConfig.CurrentIngestorServer]
		return cfg.AdminName, cfg.AdminPassword, nil, nil
	case SyncerMode:
		cfg := c.Config.FileSyncerClientConfig.SyncerServerMap[c.Config.FileSyncerClientConfig.CurrentFileSyncerServer]
		return cfg.AdminName, cfg.AdminPassword, nil, nil
	case DeepDocMode:
		cfg := c.Config.DeepDocClientConfig.DeepDocServerMap[c.Config.DeepDocClientConfig.CurrentDeepDocServer]
		return cfg.AdminName, cfg.AdminPassword, nil, nil
	default:
		return nil, nil, nil, fmt.Errorf("invalid CLI mode: %s", c.Config.CLIMode)
	}
}

// autoLogin signs in with the account configured in rf.yml, when it carries a
// password. It runs after the requested command is classified rather than in
// NewCLIWithConfig, so a stale configured password cannot block a LOGIN line
// that supplies the credentials it runs with.
func (c *CLI) autoLogin() error {
	name, password, apiKey, err := c.configuredLogin()
	if err != nil {
		return err
	}
	if name == nil || password == nil || apiKey != nil {
		return nil
	}
	return c.LoginUserInteractive(*name, *password)
}

func (c *CLI) setFilesystemClient(client *HTTPClient) {
	engine := filesystem.NewEngine()
	adapter := &httpClientAdapter{client: client}
	engine.RegisterProvider(filesystem.NewDatasetProvider(adapter))
	engine.RegisterProvider(filesystem.NewFileProvider(adapter))
	engine.RegisterProvider(filesystem.NewSkillProvider(adapter))
	c.ContextEngine = engine
}

// sanitizeCLIError returns an operator-safe rendering of a CLI
// command error. Many command handlers build their errors via
// fmt.Errorf("... %s ...", userInput) where userInput can be a
// dataset name, file path, or partial command containing secrets;
// printing err.Error() verbatim would echo that back to the
// operator's terminal in cleartext. We keep the error class (e.g.
// "not found", "invalid argument") and drop the interpolated
// user-controlled values. The full error is still available via
// err.Error() for the caller's own logging.
func sanitizeCLIError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	// Strip every single-quoted span. Many command handlers interpolate
	// user-controlled values via fmt.Errorf("... '%s' ... '%s' ...", a, b)
	// (e.g. "copy '/secret/a' to '/secret/b' failed"). A single pass only
	// catches the first one, so loop until none remain. Unmatched single
	// quotes (no closing pair before the end of the string) are left in
	// place — they likely indicate the error wasn't produced by our
	// fmt.Errorf pattern and the original text is the safer rendering.
	for {
		i := strings.Index(msg, "'")
		if i < 0 {
			break
		}
		j := strings.Index(msg[i+1:], "'")
		if j < 0 {
			break
		}
		head := strings.TrimRight(msg[:i], " ")
		tail := strings.TrimLeft(msg[i+j+2:], " ")
		switch {
		case head == "":
			msg = tail
		case tail == "":
			msg = head
		default:
			msg = head + " " + tail
		}
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return "command failed"
	}
	return msg
}

// Run starts the interactive CLI
func (c *CLI) Run() error {
	// liner.NewLiner has already switched the terminal into raw mode, so the
	// cleanup must be registered before authentication: a failed auto-login
	// returns from Run and main exits without restoring the terminal otherwise.
	if c.line != nil {
		defer c.line.Close()
	}
	if err := c.autoLogin(); err != nil {
		return fmt.Errorf("auto-login failed: %w", err)
	}
	if err := c.prepareAuth(); err != nil {
		return err
	}

	c.running = true

	// Load history from file
	histFile := HistoryFile()
	if f, err := os.Open(histFile); err == nil {
		c.line.ReadHistory(f)
		f.Close()
	}

	// Save history on exit; c.line.Close runs after it (defers are LIFO).
	defer func() {
		if f, err := os.Create(histFile); err == nil {
			c.line.WriteHistory(f)
			f.Close()
		}
	}()

	fmt.Println("Welcome to RAGFlow CLI")
	fmt.Println("Type \\? for help, \\q to quit")
	fmt.Println()

	for c.running {
		var prompt string
		switch c.Config.CLIMode {
		case APIMode:
			prompt = fmt.Sprintf("RAGFlow(api/%s)> ", c.Config.APIClientConfig.CurrentAPIServer)
		case AdminMode:
			prompt = "RAGFlow(admin)> "
		case IngestorMode:
			prompt = fmt.Sprintf("RAGFlow(ingestor/%s)> ", c.Config.IngestorClientConfig.CurrentIngestorServer)
		case SyncerMode:
			prompt = fmt.Sprintf("RAGFlow(syncer/%s)> ", c.Config.FileSyncerClientConfig.CurrentFileSyncerServer)
		case CommandMode:
			prompt = "RAGFlow(user)> "
		case DeepDocMode:
			prompt = fmt.Sprintf("RAGFlow(deepdoc/%s)> ", c.Config.DeepDocClientConfig.CurrentDeepDocServer)
		default:
			return fmt.Errorf("unexpected CLI mode: %s", c.Config.CLIMode)
		}
		input, err := c.line.Prompt(prompt)
		if err != nil {
			// Ctrl-D and a closed stdin both surface as io.EOF; retrying would
			// spin printing the same error forever.
			if errors.Is(err, io.EOF) {
				break
			}
			fmt.Printf("Error reading input: %v\n", err)
			continue
		}

		input = strings.TrimSpace(input)

		if input == "" {
			continue
		}

		// Add to history (skip meta commands and credential-bearing input)
		if recordsInHistory(input) {
			c.line.AppendHistory(input)
		}

		if err = c.execute(input); err != nil {
			// err.Error() can include user-controlled input (e.g. dataset
			// names, file paths) via fmt.Errorf("... %s ...", userInput) in
			// the command handlers. Don't echo that back to the operator
			// verbatim — log the full error server-side for debugging, and
			// show only the error type/message via a sanitized wrapper.
			fmt.Printf("ragflow-cli error: %s\n", sanitizeCLIError(err))
		}
	}

	return nil
}

// recordsInHistory reports whether input may be written to the history file.
// LOGIN statements and statements carrying a PASSWORD clause contain
// credentials, so they are never recorded.
func recordsInHistory(input string) bool {
	if strings.HasPrefix(input, "\\") {
		return false
	}
	if fields := strings.Fields(input); len(fields) > 0 && strings.EqualFold(fields[0], "LOGIN") {
		return false
	}
	lexer := NewLexer(input)
	for {
		switch tok := lexer.NextToken(); tok.Type {
		case TokenPassword:
			return false
		case TokenEOF:
			return true
		}
	}
}

func (c *CLI) execute(input string) error {
	p := NewParser(input)
	cmd, err := p.Parse(c.Config.CLIMode)
	if err != nil {
		return err
	}

	if cmd == nil {
		return nil
	}

	return c.executeCommand(cmd)
}

// executeCommand runs an already parsed command.
func (c *CLI) executeCommand(cmd *Command) error {
	// Handle meta commands
	if cmd.Type == "meta" {
		return c.handleMetaCommand(1, cmd)
	}

	// Execute the command using the client
	var result ResponseIf
	result, err := c.ExecuteCommand(1, cmd)
	if result != nil {
		result.PrintOut()
	}
	return err
}

func (c *CLI) handleMetaCommand(commandCount int, cmd *Command) error {
	command := cmd.Params["command"].(string)
	//args, _ := cmd.Params["args"].([]string)

	switch command {
	case "q", "quit", "exit":
		fmt.Println("Goodbye!")
		c.running = false
	case "?", "h", "help":
		c.printHelp()
	case "pwd":
		dir, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("get working directory: %w", err)
		}
		fmt.Println(dir)
	default:
		return fmt.Errorf("unknown meta command: \\%s", command)
	}
	return nil
}

const helpText = `
RAGFlow CLI Help
================

Meta Commands:
  \? or \h      - Show this help
  \pwd          - Show current working directory
  \q or \quit   - Exit CLI

Commands (User Mode):
  LOGIN USER 'email';                                    - Login as user
  REGISTER USER 'name' AS 'nickname' PASSWORD 'pwd';     - Register new user
  SHOW VERSION;                                          - Show version info
  PING;                                                  - Ping server
  LIST DATASETS;                                         - List user datasets
  LIST AGENTS;                                           - List user agents
  LIST CHATS;                                            - List user chats
  LIST PROVIDERS;                                        - List model providers
  LIST DEFAULT MODELS;                                   - List default models
  LIST KEYS;                                             - List API keys
  LIST AVAILABLE PROVIDERS;                              - List available LLM providers
  CREATE KEY;                                            - Create new API key
  ADD PROVIDER 'name';                                   - Create a provider without API key
  ADD PROVIDER 'name' INSTANCE 'instance' KEY 'api_key'; - Create a provider instance with API key
  DROP KEY 'key_id';                                     - Delete an API key
  DELETE PROVIDER 'name';                                - Delete a provider
  SET KEY 'api_key';                                     - Set and validate API key
  SHOW KEY;                                              - Show current API key
  SHOW PROVIDER 'name';                                  - Show provider details
  SHOW CURRENT;                                          - Show current model settings
  RESET KEY;                                             - Remove current API key
  ALTER PROVIDER 'name' INSTANCE 'instance' NAME 'new_name';
                                                         - Rename a provider instance
  USE MODEL 'model@instance@provider';                   - Set current model for chat
  CHAT MESSAGE 'message';                                - Chat using current model
  CHAT WITH 'model@instance@provider' MESSAGE 'message'; - Chat with specified model
  OPENAI_CHAT 'chat_id' 'message' [options] ;            - OpenAI-compatible chat
                                                           (run openai_chat -h for detailed options)
  CHAT COMPLETIONS 'question' [options] ;                - Chat completions via /api/v1/chat/completions
                                                           (run chat completions -h for detailed options)
  RESYNC DATASET 'name';                                 - Rebuild a dataset's index by re-ingesting every document

Commands (Admin Mode):
  LOGIN ADMIN 'email';                                   - Login as admin
  LIST USERS;                                            - List the first page of users
  LIST USERS WITH keyword 'alice' status 'active' order 'create_time' sort 'asc' page 1 page_size 10;
                                                         - Search, filter, sort, and paginate users
  User list sorting supports create_time and last_login_time.
  LIST USERS WITH role 'Reader' plan 'Pro' quota 80 days 30 page 2 page_size 10;
                                                         - Enterprise filters with pagination
  LIST USERS STORAGE TOP 20;                             - Enterprise storage ranking, top results
  LIST USERS DOCUMENTS PAGE 2 PAGE_SIZE 10;               - Enterprise document ranking, paginated
  LIST USERS INDEX TOP 20;                               - Enterprise index ranking (individual indices)
  Only storage, documents and index support top. Do not combine top with page or page_size.
  In EE user filters, days limits recent logins.
  WITH text values must be quoted. JSON output includes users and total.

Filesystem Commands (no quotes):
  ls [path]                    - List resources
                                 e.g., ls                   - List root (providers and folders)
                                 e.g., ls datasets          - List all datasets
                                 e.g., ls datasets/kb1      - Show dataset info
                                 e.g., ls myfolder          - List files in 'myfolder' (file_manager)
  list [path]                  - Same as ls
  search [options]             - Search resources in datasets
                                 Use 'search -h' for detailed options
  cat <path>                   - Show file content
                                 e.g., cat files/docs/file.txt  - Show file content
                                 Note: cat datasets or cat datasets/kb1 will error

Examples:
  ragflow-cli --api "LIST DATASETS"            # SQL mode (with quotes)
  ragflow-cli ls datasets                      # Filesystem mode (no quotes)
  ragflow-cli ls files                         # List files in root
  ragflow-cli cat datasets                     # Error: datasets is a directory
  ragflow-cli ls files/myfolder                # List folder contents
  ragflow-cli -o json ws ls                    # JSON output

For more information, see documentation.

`

func (c *CLI) printHelp() {
	fmt.Print(helpText)
	fmt.Print(eeUserHelp())
}

// Cleanup performs cleanup before exit
func (c *CLI) Cleanup() {
	// Close liner to restore terminal settings
	if c.line != nil {
		c.line.Close()
	}
}

// RunSingleCommand executes a single command and exits
func (c *CLI) RunSingleCommand(command *string) error {
	// Ensure cleanup is called on exit to restore terminal settings
	defer c.Cleanup()

	p := NewParser(*command)
	cmd, err := p.Parse(c.Config.CLIMode)
	if err != nil {
		return err
	}
	if cmd == nil {
		return nil
	}

	// A LOGIN line establishes the credentials; it never consumes the ones
	// already configured. Auto-login and preparation for it would prompt for
	// the configured account's password first, which is not the credential
	// the command needs and which a non-interactive run cannot answer.
	if !establishesCredentials(cmd) {
		if err := c.autoLogin(); err != nil {
			return fmt.Errorf("auto-login failed: %w", err)
		}
		if err := c.prepareAuth(); err != nil {
			return err
		}
	}

	return c.executeCommand(cmd)
}

// establishesCredentials reports whether the parsed command supplies the
// credentials it runs with, so configured-account authentication can be
// skipped. Every mode parses LOGIN into its own *_login_user command, and each
// handler asks for the target account's password.
func establishesCredentials(cmd *Command) bool {
	return strings.HasSuffix(cmd.Type, "_login_user")
}

// prepareAuth brings the client to an authenticated state before any command
// runs, so the interactive loop and a single command share one login path: a
// supplied username without a password prompts, and an API key needs no login.
func (c *CLI) prepareAuth() error {
	name, password, apiKey, err := c.configuredLogin()
	if err != nil {
		return err
	}
	if name == nil || password != nil || apiKey != nil {
		return nil
	}
	return c.promptAndVerifyPassword(*name)
}

func (c *CLI) promptAndVerifyPassword(username string) error {
	const maxAttempts = 3
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		fmt.Printf("Please input your password: ")

		entered, err := c.readPassword()
		if err != nil {
			return err
		}

		if entered == "" {
			if attempt < maxAttempts {
				fmt.Println("Password cannot be empty, please try again")
				continue
			}
			return errors.New("no password provided after 3 attempts")
		}

		if err = c.VerifyAuth(username, entered); err != nil {
			if attempt < maxAttempts {
				fmt.Printf("Authentication failed (%d/%d attempts)\n", attempt, maxAttempts)
				continue
			}
			return fmt.Errorf("authentication failed after %d attempts", maxAttempts)
		}

		return nil
	}
	return errors.New("no password provided after 3 attempts")
}

func (c *CLI) readPassword() (string, error) {
	if c.PasswordPrompt != nil {
		return c.PasswordPrompt("")
	}
	return ReadPassword()
}

// VerifyAuth verifies authentication if needed
func (c *CLI) VerifyAuth(username, password string) error {
	// Otherwise, use username/password authentication
	if username == "" {
		return fmt.Errorf("username is required")
	}

	if password == "" {
		return fmt.Errorf("password is required")
	}

	err := c.LoginUserInteractive(username, password)
	return err
}

func (c *CLI) GetPublicKeyPEM() ([]byte, error) {

	var publicKeyFile *string = nil
	switch c.Config.CLIMode {
	case AdminMode:
		publicKeyFile = c.Config.AdminClientConfig.KeyFile
	case APIMode, CommandMode:
		publicKeyFile = c.Config.APIClientConfig.APIServerMap[c.Config.APIClientConfig.CurrentAPIServer].KeyFile
	}
	if publicKeyFile == nil {
		result := "-----BEGIN PUBLIC KEY-----\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEArq9XTUSeYr2+N1h3Afl/\nz8Dse/2yD0ZGrKwx+EEEcdsBLca9Ynmx3nIB5obmLlSfmskLpBo0UACBmB5rEjBp\n2Q2f3AG3Hjd4B+gNCG6BDaawuDlgANIhGnaTLrIqWrrcm4EMzJOnAOI1fgzJRsOO\nUEfaS318Eq9OVO3apEyCCt0lOQK6PuksduOjVxtltDav+guVAA068NrPYmRNabVK\nRNLJpL8w4D44sfth5RvZ3q9t+6RTArpEtc5sh5ChzvqPOzKGMXW83C95TxmXqpbK\n6olN4RevSfVjEAgCydH6HN6OhtOQEcnrU97r9H0iZOWwbw3pVrZiUkuRD1R56Wzs\n2wIDAQAB\n-----END PUBLIC KEY-----"
		return []byte(result), nil
	}

	publicKeyPEM, err := os.ReadFile(*publicKeyFile)
	if err != nil {
		return []byte(""), fmt.Errorf("failed to read public key: %w", err)
	}
	return publicKeyPEM, nil
}

// printSearchHelp prints help for the search command
func printSearchHelp() {
	help := `Search command usage: search <query> [path] [-n number]

Search for content in datasets or skills.

Arguments:
  <query>                Search query (required)
                         Example: "machine learning"
  [path]                 Path to search in (default: datasets)
                         Supports:
                           - 'datasets' (all datasets)
                           - 'datasets/<kb_name>' (specific dataset)
                           - 'skills' (default skill space)
                           - 'skills/<space_name>' (specific skill space)
                         Example: skills/space1

Options:
  -n, --number <num>     Number of results to return (default: 10)
                         Example: -n 20
  -h, --help             Show this help message

Output:
  Default output format is JSON. Use --output plain, --output table, or --output csv for other formats.

Examples:
  search "neural networks"                          # Search all datasets
  search "AI" datasets/kb1                          # Search in kb1
  search "RAG" skills/space1 -n 20                    # Search skills in hub1, return 20 results
  search "data processing" skills                   # Search skills (default space)

Datasets syntax (full filter set):
  search 'query' on datasets 'kb_names' [with <option> <value> ...] [;]

  'kb_names' is a single quoted string. Pass one name for a single
  dataset, or a comma-separated list (no spaces) to search across
  multiple datasets in one call:
    'kb1'                  # one dataset
    'kb1,kb2'              # two datasets
    'kb1,kb2,kb3'          # three datasets

  When 'on datasets' is given, the search runs against the named
  dataset(s) and accepts the full WITH-option set below.

  WITH options (space-separated, not comma-separated):
    top_k                   <int>     Number of results (default 5)
    page_size               <int>     Page size for pagination
    page                    <int>     Page number (1-based)
    similarity_threshold    <float>   Minimum similarity score (0.0-1.0)
    vector_similarity_weight <float>  Weight given to vector vs text score
    keyword                 true|false  Enable keyword extraction via LLM
    rerank_id               'id'      Rerank model to apply
    search_id               'id'      Apply a saved search configuration
    metadata_condition      '<json>'  Metadata filter (must be valid JSON)
    cross_languages         ['a','b'] Source languages to translate from
    document_ids            ['d1',...] Restrict to specific document ids

  Examples:
    search 'AI' on datasets 'kb_chinese' with top_k 10;
    search 'AI' on datasets 'kb1' 'kb2' with top_k 20 similarity_threshold 0.3 cross_languages ['Chinese']
        document_ids ['d1', 'd2'];
    search 'manual' on datasets 'kb1' with
        metadata_condition '{"logic":"and","conditions":[{"name":"author","comparison_operator":"=","value":"Luo"}]}';
`
	fmt.Println(help)
}

// printOpenaiChatHelp prints help for the OPENAI_CHAT command.
func printOpenaiChatHelp() {
	help := `OPENAI_CHAT — hit POST /api/v1/openai/<chat_id>/chat/completions

Syntax:
  OPENAI_CHAT 'chat_id' 'message'
       [system "..."]
       [history "user:...;assistant:...;user:..."]
       [history_delimiter "<char>"]
       [model <string>]
       [temperature <float>] [max_tokens <int>] [stream <bool>]
       [top_p <float>] [frequency_penalty <float>] [presence_penalty <float>]
       [extra_body <json>] ;

Required positional:
  'chat_id'   the dialog id (becomes the URL path segment)
  'message'   the user message content

Named options (any order; all optional with defaults):
  system            '...'           override the system prompt
  history           '...'           prior turns: user:...;assistant:...;user:...
  history_delimiter '...'           turn separator for history (default ';')
  model             '...'           'model' (sentinel) or composite (default 'model')
  temperature       <float>         0..2  (default 0)
  max_tokens        <int>           (default 0 = server/model default)
  stream            <bool>          true|false  (default false)
  top_p             <float>         0..1
  frequency_penalty <float>         -2..2
  presence_penalty  <float>         -2..2
  extra_body        <json>          '{"reference":true,...}'

Defaults:
  model       'model'  — server resolves to the dialog's configured LLM
  stream      false
  temperature 0
  history_delimiter ';'      — commas in content survive unchanged

extra_body allowlist:
  reference            bool
  reference_metadata   { include?: bool, fields?: string[] }
  metadata_condition   { logic?: "and"|"or", conditions?: [{key, operator, value}] }

Examples:
  OPENAI_CHAT 'cid' 'Hello, how are you?';
  OPENAI_CHAT 'cid' 'Hello' model 'Qwen/Qwen3-8B@ling@SILICONFLOW' temperature 0.7 max_tokens 512;
  OPENAI_CHAT 'cid' 'Hello' stream true;
  OPENAI_CHAT 'cid' 'next' system 'You are concise.' history 'user:q1;assistant:a1';
  OPENAI_CHAT 'cid' 'Hello' extra_body '{"reference":true,"metadata_condition":{"logic":"and","conditions":[{"key":"doc_type","operator":"is","value":"faq"}]}}';
`
	fmt.Println(help)
}

// printChatCompletionsHelp prints help for the CHAT COMPLETIONS command.
func printChatCompletionsHelp() {
	help := `CHAT COMPLETIONS — hit POST /api/v1/chat/completions

Syntax:
  CHAT COMPLETIONS 'question'
       chat_id '...'
       [session "..."] [llm "..."]
       [system "..."] [history "..."] [history_delimiter "<char>"]
       [temperature <float>] [max_tokens <int>] [stream <bool>]
       [top_p <float>] [frequency_penalty <float>] [presence_penalty <float>]
       [legacy <bool>] ;

Required positional:
  'question'  the user question

Named options (any order; all optional with defaults):
  chat_id           '...'  the dialog id (optional)
  session           '...'  existing session/conversation id
  llm               '...'  override the dialog's LLM
  system            '...'  override the system prompt
  history           '...'  prior turns: user:...;assistant:...;user:...
  history_delimiter '...'  turn separator for history (default ';')
  temperature       <float>  0..2  (default 0)
  max_tokens        <int>    (default 0 = server/model default)
  stream            <bool>   true|false  (default false)
  top_p             <float>  0..1
  frequency_penalty <float>  -2..2
  presence_penalty  <float>  -2..2
  legacy            <bool>   use legacy SSE format

Defaults:
  stream            false
  temperature       0
  history_delimiter ';'

Examples:
  CHAT COMPLETIONS 'Hello, how are you?' chat_id 'cid';
  CHAT COMPLETIONS 'Explain quantum computing' chat_id 'cid' stream true;
  CHAT COMPLETIONS 'Next question' chat_id 'cid' session 'sess-abc123';
  CHAT COMPLETIONS 'What about X?' chat_id 'cid' system 'You are a helpful assistant.' history 'user:Tell me about Y;assistant:Y is...';
  CHAT COMPLETIONS 'Summarize' chat_id 'cid' llm 'Qwen/Qwen3-8B@ling@SILICONFLOW' temperature 0.7 max_tokens 512;
`
	fmt.Println(help)
}
