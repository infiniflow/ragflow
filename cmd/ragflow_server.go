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

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity/models"
	"ragflow/internal/ingestion/ingestor"
	_ "ragflow/internal/ingestion/wire"
	"ragflow/internal/migration"
	"ragflow/internal/server"
	apipkg "ragflow/internal/server/api"
	"ragflow/internal/server/bootstrap"
	"ragflow/internal/server/config"
	"ragflow/internal/server/deepdoc"
	deepdocpkg "ragflow/internal/server/deepdoc"
	"ragflow/internal/server/desktop"
	"ragflow/internal/server/local"
	"ragflow/internal/service"
	"ragflow/internal/service/billing"
	"ragflow/internal/service/dataset"
	"ragflow/internal/service/document"
	"ragflow/internal/storage"
	"ragflow/internal/syncer"
	"ragflow/internal/utility"
)

func isStandaloneDeepDocServer(serverType common.ServerType) bool {
	return serverType == common.ServerTypeDeepDocCPU || serverType == common.ServerTypeDeepDocGPU
}

// parseArgsFrom parses argv (argv[0] is the program name, mirroring os.Args)
// into a bootstrap.ServerArgs using kingpin. An omitted port or log level
// leaves its field nil so configuration and environment values can take effect.
func parseArgsFrom(argv []string) (*bootstrap.ServerArgs, error) {

	args := &bootstrap.ServerArgs{}
	app := kingpin.New("ragflow_server", "RAGFlow server")

	args.ConfigPath = app.Flag("config", "Config path").Short('f').String()
	args.DataDir = app.Flag("data-dir", "Data directory for the in-process backends (desktop build only)").String()
	args.UI = app.Flag("ui", "Serve the bundled web UI on a loopback port (desktop build only)").Bool()
	args.UIReadyFile = app.Flag("ui-ready-file", "Where to publish the UI URL for the window shell (desktop build only)").String()
	desktop.RegisterSettingsFlag(app, args)
	args.EnablePProf = app.Flag("profile", "Enable pprof profiling").Bool()
	var logLevelSet, portSet bool
	args.LogLevel = app.Flag("log-level", "Log level").IsSetByUser(&logLevelSet).String()
	args.Port = app.Flag("port", "HTTP port (API by default, admin with --admin)").IsSetByUser(&portSet).Int()
	allowNewerDatabase := app.Flag("not-check-database", "Start against a newer metadata database").Hidden().Bool()
	var migrateUntilSet, migrateRerunSet bool
	migrateUntil := app.Flag("migrate-until", "Stop after applying this database migration version").IsSetByUser(&migrateUntilSet).Int()
	migrateRerun := app.Flag("migrate-rerun", "Rerun one already applied database migration version and exit").IsSetByUser(&migrateRerunSet).Int()
	migrationParams := app.Flag("migration-param", "Migration-specific parameter in VERSION:NAME=VALUE form; repeatable").Strings()
	validateFlags := registerEEFlags(app, args)

	modes := []string{"admin", "api", "ingestor", "syncer", "chatter", "migrate"}
	modes = append(modes, editionServerModes()...)
	modeFlags := make([]*bool, len(modes))
	for i, mode := range modes {
		modeFlags[i] = app.Flag(mode, fmt.Sprintf("Enable %s mode", mode)).Bool()
	}

	// kingpin owns --help itself, so registering another "help" flag above would
	// fail with "duplicate long flag --help". Handle -h/--help and -v/--version
	// ourselves: keep them out of app.Parse, and return early so no server-only
	// validation runs. Also return parse errors instead of letting MustParse
	// os.Exit (which kills the test binary and hides the failing case).
	help, version := false, false
	rest := make([]string, 0, len(argv))
	if len(argv) > 0 {
		rest = append(rest, argv[0])
	}
	for _, arg := range argv[1:] {
		switch arg {
		case "-h", "--help":
			help = true
		case "-v", "--version":
			version = true
		default:
			rest = append(rest, arg)
		}
	}
	args.HelpFlag = &help
	args.VersionFlag = &version

	if _, err := app.Parse(rest[1:]); err != nil {
		return nil, err
	}
	args.AllowNewerDatabase = *allowNewerDatabase
	if migrateUntilSet {
		if *migrateUntil <= 0 {
			return nil, fmt.Errorf("invalid --migrate-until %d: version must be positive", *migrateUntil)
		}
		args.MigrationStopAfter = *migrateUntil
	}
	if migrateRerunSet {
		if *migrateRerun <= 0 {
			return nil, fmt.Errorf("invalid --migrate-rerun %d: version must be positive", *migrateRerun)
		}
		args.MigrationRerun = *migrateRerun
	}
	parameters, err := parseMigrationParameters(*migrationParams)
	if err != nil {
		return nil, err
	}
	args.MigrationParameters = parameters
	if help || version {
		return args, nil
	}

	for i, enabled := range modeFlags {
		if !*enabled {
			continue
		}
		if args.Mode != nil {
			return nil, fmt.Errorf("only one mode flag may be specified: --%s and --%s", *args.Mode, modes[i])
		}
		args.Mode = &modes[i]
	}
	hasMigrationOptions := args.MigrationStopAfter > 0 || args.MigrationRerun > 0 || len(args.MigrationParameters) > 0
	if hasMigrationOptions && (args.Mode == nil || *args.Mode != "migrate") {
		return nil, errors.New("migration options require --migrate")
	}
	if args.MigrationStopAfter > 0 && args.MigrationRerun > 0 {
		return nil, errors.New("--migrate-until and --migrate-rerun cannot be used together")
	}

	args.InitSuperUser = args.InitSuperUser || (args.Mode != nil && *args.Mode == "admin")
	if err := validateFlags(); err != nil {
		return nil, err
	}

	if logLevelSet {
		switch *args.LogLevel {
		case "debug", "info", "warn", "error":
		default:
			return nil, fmt.Errorf("invalid --log-level %s: must be debug, info, warn, or error", *args.LogLevel)
		}
	} else {
		args.LogLevel = nil
	}
	if portSet {
		if *args.Port < config.MinPort || *args.Port > config.MaxPort {
			return nil, fmt.Errorf("invalid --port %d: must be in [%d, %d]", *args.Port, config.MinPort, config.MaxPort)
		}
	} else {
		args.Port = nil
	}

	return args, nil
}

func parseMigrationParameters(values []string) (map[int]map[string]string, error) {
	parameters := make(map[int]map[string]string)
	for _, value := range values {
		versionText, assignment, found := strings.Cut(strings.TrimSpace(value), ":")
		if !found {
			return nil, fmt.Errorf("invalid --migration-param %q: expected VERSION:NAME=VALUE", value)
		}
		version, err := strconv.Atoi(versionText)
		if err != nil || version <= 0 {
			return nil, fmt.Errorf("invalid migration version in --migration-param %q", value)
		}
		name, parameterValue, found := strings.Cut(assignment, "=")
		name = strings.TrimSpace(name)
		parameterValue = strings.TrimSpace(parameterValue)
		if !found || name == "" || parameterValue == "" {
			return nil, fmt.Errorf("invalid --migration-param %q: expected VERSION:NAME=VALUE", value)
		}
		if parameters[version] == nil {
			parameters[version] = make(map[string]string)
		}
		if _, exists := parameters[version][name]; exists {
			return nil, fmt.Errorf("duplicate migration parameter %q for version %d", name, version)
		}
		parameters[version][name] = parameterValue
	}
	return parameters, nil
}

func printHelp(_ *bootstrap.ServerArgs) {
	fmt.Fprintf(os.Stderr, "Usage: %s [OPTIONS]\n\n", os.Args[0])
	fmt.Fprintln(os.Stderr, "RAGFlow Server - runs admin, API, ingestor, syncer and chatter in one process by default.")
	fmt.Fprintln(os.Stderr, "Default startup runs database migrations and initializes the superuser automatically.")
	fmt.Fprintln(os.Stderr, "Default ports: admin 9381, API 9380.")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Select at most one mode:")
	fmt.Fprintln(os.Stderr, "  --admin            \tRun only the admin server and initialize the superuser")
	fmt.Fprintln(os.Stderr, "  --api              \tRun only the API server")
	fmt.Fprintln(os.Stderr, "  --ingestor         \tRun only the ingestion worker")
	fmt.Fprintln(os.Stderr, "  --syncer           \tRun only the file syncer")
	fmt.Fprintln(os.Stderr, "  --chatter          \tRun only the chat-channel service")
	fmt.Fprintln(os.Stderr, "  --migrate          \tRun database migrations and exit")
	fmt.Fprintln(os.Stderr, "  --migrate-until VERSION\tStop after this migration version")
	fmt.Fprintln(os.Stderr, "  --migrate-rerun VERSION\tRerun one previously applied migration")
	fmt.Fprintln(os.Stderr, "  --migration-param VERSION:NAME=VALUE\tSet a migration-specific parameter")
	fmt.Fprintln(os.Stderr, "Run --migrate before starting individual services.")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  -f, --config string\tPath to configuration file")
	fmt.Fprintln(os.Stderr, "  --data-dir string  \tData directory for in-process backends (desktop build only)")
	fmt.Fprintln(os.Stderr, "  --ui               \tServe the bundled web UI on a loopback port (desktop build only)")
	fmt.Fprintln(os.Stderr, "  --ui-ready-file string\tPublish the UI URL to this file for the window shell")
	desktop.PrintSettingsFlagHelp()
	fmt.Fprintln(os.Stderr, "  -v, --version      \tPrint version information and exit")
	fmt.Fprintln(os.Stderr, "  --log-level string \tLog level: debug, info, warn, error (default: warn)")
	fmt.Fprintln(os.Stderr, "  --port int         \tHTTP port: API by default, admin with --admin (1-65535)")
	fmt.Fprintln(os.Stderr, "  --profile          \tEnable pprof server")
	fmt.Fprintln(os.Stderr, "  -h, --help         \tShow this help message and exit")
	printEEHelp()
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	defer cancel()

	arguments, err := parseArgsFrom(os.Args)
	if err != nil {
		fmt.Printf("Failed to parse arguments: %v\n", err)
		os.Exit(1)
	}

	if *arguments.HelpFlag {
		printHelp(arguments)
		return
	}

	if *arguments.VersionFlag {
		fmt.Printf("RAGFlow version: %s\n", common.GetRAGFlowVersion())
		return
	}

	desktop.SetDesktopShutdownCancel(cancel)
	defer desktop.RemoveOwnDaemonRuntime()
	// What the build tag changes: the desktop build boots its in-process
	// backends here, before the configuration is read, and stops them on the way
	// out. The server build starts none, so its stop function does nothing.
	stopBackends, err := desktop.StartDesktopBackends(ctx, arguments)
	if err != nil {
		desktop.ReportDesktopStartupError(arguments, err)
		fmt.Fprintf(os.Stderr, "Failed to start the desktop backends: %v\n", err)
		os.Exit(1)
	}
	defer stopBackends()

	// --ui (desktop build) serves the bundled frontend once the servers report
	// ready: the UI proxies to them, so it must not listen before they do. Every
	// service calls the hook, and startUIServer is idempotent.
	onReady := arguments.Ready
	arguments.Ready = func() error {
		if onReady != nil {
			if err := onReady(); err != nil {
				return err
			}
		}
		return desktop.StartUIServer(ctx, arguments)
	}

	if err = runServer(ctx, cancel, arguments); err != nil {
		desktop.ReportDesktopStartupError(arguments, err)
		fmt.Fprintf(os.Stderr, "Failed to start RAGFlow: %v\n", err)
		os.Exit(1)
	}
}

func runServer(ctx context.Context, _ context.CancelFunc, arguments *bootstrap.ServerArgs) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	serverType := common.ServerTypeStandalone
	serverName := "ragflow_standalone"
	if arguments.Mode != nil {
		serverType = bootstrap.GetServerType(arguments)
		serverName = bootstrap.TempServerName(serverType, arguments.Name)
	}

	// Init local variables
	server.InitLocalVariables()

	// Init logger from arguments
	logLevel := bootstrap.GetLogLevel(arguments)
	if common.LogLevelHigherThanInfo(logLevel) {
		logLevel = "info"
	}
	common.InitLogger(logLevel, common.FileOutput{}, serverName)
	defer common.SyncLog()

	var configPath string
	if arguments.ConfigPath != nil {
		configPath = *arguments.ConfigPath
	}

	// Read config file
	if err := server.Init(configPath); err != nil {
		return fmt.Errorf("initialize configuration: %w", err)
	}

	// Set log level according to config file
	globalConfig := server.GetConfig()
	// The desktop build started its own cache, queue and object store; repoint
	// the parsed configuration at them before anything dials out. A no-op in
	// the server build.
	bootstrap.ApplyConfigOverrides(globalConfig)
	resolvedLogLevel, err := globalConfig.ResolveLogLevel(arguments.LogLevel)
	if err != nil {
		return err
	}
	globalConfig.SetLogLevel(resolvedLogLevel)

	var port int
	if arguments.Port != nil {
		port = *arguments.Port
	}
	if serverType == common.ServerTypeStandalone || serverType == common.ServerTypeAPI {
		if arguments.Port != nil {
			err = globalConfig.SetAPIServerHTTPPort(port)
			if err != nil {
				return err
			}
		}
	}

	// --port names the admin port only when the process serves the admin API
	// alone. A standalone process runs both listeners, so applying the same
	// value to each would make one of them fail to bind.
	if serverType == common.ServerTypeAdmin {
		if arguments.Port != nil {
			err = globalConfig.SetAdminHTTPPort(port)
			if err != nil {
				return err
			}
		}
	}

	if serverType != common.ServerTypeStandalone {
		arguments.Name = globalConfig.GetServerName(*arguments.Mode)
		serverName, err = bootstrap.ResolveServerName(*arguments.Mode, arguments.Name, port)
		if err != nil {
			return err
		}
		arguments.Name = &serverName
	}
	server.SetServerName(serverName)
	bootstrap.SetLogger(serverName, resolvedLogLevel)
	onReady := arguments.Ready
	arguments.Ready = func() error {
		if err := common.SetLogLevel(resolvedLogLevel); err != nil {
			return fmt.Errorf("set runtime log level: %w", err)
		}
		if onReady != nil {
			return onReady()
		}
		return nil
	}
	if globalConfig.GetMode() == "debug" {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	local.InitAdminStatus()
	auditConfig := globalConfig.GetAuditConfig()
	if err = common.InitAudit(auditConfig.Type, auditConfig.GetFileOutput(), serverName); err != nil {
		return fmt.Errorf("initialize audit logger: %w", err)
	}
	defer common.SyncAudit()
	if *arguments.EnablePProf {
		if err = bootstrap.StartPProf(); err != nil {
			common.Error("pprof server failed", err)
			return err
		}
	}

	if isStandaloneDeepDocServer(serverType) {
		return deepdoc.StartServer(ctx, serverName, serverType, arguments)
	}

	common.Info("Starting RAGFlow", zap.String("server", serverName))
	// Keep the full configuration dump tied to the operator's chosen verbosity.
	if !common.LogLevelHigherThanInfo(resolvedLogLevel) {
		server.PrintAll()
	}
	defer func() {
		if dao.DB == nil {
			return
		}
		db, err := dao.DB.DB()
		if err != nil {
			common.Error("Failed to get database for shutdown", err)
			return
		}
		if err := db.Close(); err != nil {
			common.Error("Failed to close database", err)
		}
	}()

	if err = dao.InitDB(); err != nil {
		return fmt.Errorf("initialize database: %w", err)
	}
	if err = desktop.EnsureLocalSourceTables(ctx); err != nil {
		return fmt.Errorf("initialize desktop local source tables: %w", err)
	}
	allowNewerDatabase := serverType != common.ServerTypeMigrate && arguments.AllowNewerDatabase
	needsMigration, err := migration.NeedsMigration(ctx, dao.DB, allowNewerDatabase)
	if err != nil {
		return err
	}
	requireMigration := serverType == common.ServerTypeStandalone || serverType == common.ServerTypeMigrate
	migrationOptions := migration.Options{
		StopAfter:  arguments.MigrationStopAfter,
		Rerun:      arguments.MigrationRerun,
		Parameters: arguments.MigrationParameters,
	}
	requestedMigrationRun := arguments.MigrationStopAfter > 0 || arguments.MigrationRerun > 0 || len(arguments.MigrationParameters) > 0
	if needsMigration || (serverType == common.ServerTypeMigrate && requestedMigrationRun) {
		if !requireMigration {
			return errors.New("database migration required. Run ragflow_server --migrate before starting")
		}
		err = migration.MigrateWithOptions(ctx, dao.DB, migrationOptions)
		if err != nil {
			return err
		}
		common.Info("Database migrations completed")
	}
	if serverType == common.ServerTypeMigrate {
		if !needsMigration {
			common.Info("Database is already up to date")
		}
		return nil
	}
	if err = models.InitProviderManager(filepath.Join(utility.ConfDir(), "models")); err != nil {
		return fmt.Errorf("load model providers: %w", err)
	}
	if err = engine.InitDocEngine(ctx); err != nil {
		return fmt.Errorf("initialize doc engine: %w", err)
	}
	defer func() {
		if err := engine.Close(); err != nil {
			common.Error("Failed to close doc engine", err)
		}
	}()
	if err = kvrocks.Init(ctx); err != nil {
		return fmt.Errorf("initialize Kvrocks: %w", err)
	}
	defer kvrocks.Close()
	if err = storage.Init(ctx); err != nil {
		return fmt.Errorf("initialize storage: %w", err)
	}
	defer storage.CloseStorage()
	if err = engine.InitMessageQueue(); err != nil {
		return fmt.Errorf("initialize message queue: %w", err)
	}
	if closer, ok := engine.GetMessageQueueEngine().(io.Closer); ok {
		defer func() {
			if err := closer.Close(); err != nil {
				common.Error("Failed to close message queue", err)
			}
		}()
	}
	if err = server.InitVariables(kvrocks.Get()); err != nil {
		common.Warn("Failed to initialize server variables from Redis, using defaults", zap.Error(err))
	}

	needTokenizer := serverType == common.ServerTypeStandalone || serverType == common.ServerTypeAPI || serverType == common.ServerTypeIngestion
	if needTokenizer {
		if err = billing.Init(ctx, globalConfig.GetBillingConfig()); err != nil {
			return fmt.Errorf("initialize billing: %w", err)
		}
	}
	if serverType == common.ServerTypeStandalone || serverType == common.ServerTypeAPI {
		if err = billing.Start(ctx); err != nil {
			return fmt.Errorf("start billing: %w", err)
		}
		// A metadata write touches the document engine before it can record the
		// version that describes it, and the two cannot commit together. What a dead
		// process left between them is repaired once here, and afterwards by the next
		// write to the same document - so this is a sweep, not a loop.
		document.SweepMetadataIntentsOnce(ctx)
		// A derived write (visibility, title) touches the engine before the row that
		// owns the value, and the same holds: what a dead process left is put back
		// once here, and afterwards when those documents are written again.
		document.SweepProjectionIntentsOnce(ctx)
		// An upload writes its object before the row that names it commits, and
		// object storage cannot join that transaction. What a dead process left is
		// removed once here; a build that keeps no such record runs no sweep.
		document.SweepBlobIntentsOnce(ctx)
		// A dataset's derived columns (its ranking weight) are rewritten across
		// every chunk outside the transaction that changed the row. A debt an
		// earlier process left is refreshed once here from the row, which is the
		// only truth both stores share.
		dataset.SweepDatasetEngineIntentsOnce(ctx)
		// Which metadata fields meet their contract depends on the values in the
		// document engine. The datasets whose values have to be read are queued in
		// the metadata database: all of the existing ones by the migration, and
		// later the ones whose fields change.
		defer service.StartMetadataContractChecks(ctx)()
	}

	if err = server.StartServer(ctx, cancel, serverName, serverType); err != nil {
		return err
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer shutdownCancel()
		if err := server.ShutdownServer(shutdownCtx); err != nil {
			common.Error("Failed to stop server services", err)
		}
	}()
	defer cancel()

	var services *bootstrap.AgentServices
	if needTokenizer {
		if err = deepdocpkg.RegisterNativeDeepDoc(arguments); err != nil {
			return fmt.Errorf("register in-process DeepDoc backend: %w", err)
		}
		closeTokenizer, err := bootstrap.InitializeAgentTokenizer()
		if err != nil {
			return err
		}
		defer closeTokenizer()
		bootstrap.SetIngestLog(serverName)
		defer common.SyncIngestLog()
		services = bootstrap.NewAgentServices(globalConfig.GetMemoryConfig())
	}
	// Stop and join service work before closing any process-wide resource.
	defer cancel()
	switch serverType {
	case common.ServerTypeStandalone:
		return standaloneRun(ctx, cancel, arguments, services)
	case common.ServerTypeAdmin:
		return runAdminServer(ctx, serverType, serverName, arguments)
	case common.ServerTypeAPI:
		return apipkg.Run(ctx, serverName, arguments, services)
	case common.ServerTypeIngestion:
		return ingestor.Run(ctx, serverType, serverName, cancel, arguments, services)
	case common.ServerTypeFileSyncer:
		return syncer.Run(ctx, serverType, serverName, cancel, arguments)
	case common.ServerTypeChatter:
		return runChatterServer(ctx, serverType, arguments)
	default:
		if handled, err := runEditionMode(ctx, cancel, serverName, serverType, arguments); handled {
			return err
		}
		return fmt.Errorf("unsupported server mode %q", *arguments.Mode)
	}
}

func standaloneRun(ctx context.Context, cancel context.CancelFunc, arguments *bootstrap.ServerArgs, services *bootstrap.AgentServices) error {
	runCtx, failCause := context.WithCancelCause(ctx)
	fail := func(err error) {
		// Record the cause before cancelling the parent: cancelling the parent
		// first would propagate context.Canceled into runCtx and swallow the
		// real startup error, making the sidecar exit 0 silently.
		failCause(err)
		cancel()
	}
	defer fail(nil)

	var wg sync.WaitGroup

	for _, mode := range standaloneModes() {
		if runCtx.Err() != nil {
			break
		}
		if err := startStandaloneService(runCtx, fail, cancel, &wg, arguments, services, mode); err != nil {
			fail(err)
			break
		}
	}
	if runCtx.Err() == nil && arguments.Ready != nil {
		if err := arguments.Ready(); err != nil {
			fail(err)
		}
	}

	<-runCtx.Done()
	wg.Wait()

	cause := context.Cause(runCtx)
	if errors.Is(cause, context.Canceled) {
		return nil
	}
	return cause
}

func startStandaloneService(ctx context.Context, fail func(error), cancel context.CancelFunc, wg *sync.WaitGroup, arguments *bootstrap.ServerArgs, services *bootstrap.AgentServices, mode string) error {
	serviceArgs := *arguments
	serviceArgs.Mode = &mode
	serviceArgs.InitSuperUser = mode == "admin"

	globalConfig := server.GetConfig()

	var port int
	switch mode {
	case "admin":
		port = globalConfig.GetAdminServerConfig().HTTPPort
	case "api":
		port = globalConfig.GetAPIServerConfig().HTTPPort
	}
	name, err := bootstrap.ResolveServerName(mode, globalConfig.GetServerName(mode), port)
	if err != nil {
		return err
	}
	serviceArgs.Name = &name

	ready := make(chan struct{})
	serviceArgs.Ready = func() error { close(ready); return nil }

	wg.Add(1)
	go func() {
		defer wg.Done()
		var runErr error
		switch mode {
		case "admin":
			runErr = runStandaloneAdmin(ctx, &serviceArgs)
		case "api":
			runErr = apipkg.Run(ctx, "standalone_api", &serviceArgs, services)
		case "ingestor":
			runErr = ingestor.Run(ctx, common.ServerTypeStandalone, "standalone_ingestor", cancel, &serviceArgs, services)
		case "syncer":
			runErr = syncer.Run(ctx, common.ServerTypeStandalone, "standalone_syncer", cancel, &serviceArgs)
		case "chatter":
			runErr = runStandaloneChatter(ctx, &serviceArgs)
		}
		if runErr != nil {
			if !(errors.Is(runErr, context.Canceled) && ctx.Err() != nil) {
				fail(fmt.Errorf("%s: %w", mode, runErr))
			}
		} else if ctx.Err() == nil {
			fail(fmt.Errorf("%s exited unexpectedly", mode))
		}
	}()

	timer := time.NewTimer(5 * time.Minute)
	defer timer.Stop()
	select {
	case <-ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return fmt.Errorf("%s startup timed out", mode)
	}
}
