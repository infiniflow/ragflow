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

package common

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func GetEnv(key string) string {
	return os.Getenv(key)
}

// GetEnvInt reads a whole-number setting, falling back to def when the variable
// is unset or not a number. A typo degrades to the default rather than to zero:
// zero is a meaningful value for several of these knobs (a disabled ceiling), so
// treating a malformed value as zero would silently turn a limit off.
func GetEnvInt(key string, def int) int {
	raw := strings.TrimSpace(GetEnv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func GetEnvSmall(key string) string {
	return strings.ToLower(GetEnv(key))
}

// GetEnvBool reads a boolean setting, falling back to def when the variable is
// unset, blank, or not a boolean. strconv.ParseBool already accepts
// 1/t/T/TRUE/True/true and 0/f/FALSE/False/false, so malformed values degrade
// to the default rather than to a fixed zero/false — the caller's def is the
// only fallback, in either direction.
func GetEnvBool(key string, def bool) bool {
	raw := strings.TrimSpace(GetEnv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return def
	}
	return v
}

// SplitCommaList reads a comma-separated list, trimming each entry and dropping
// empty ones. An unset, blank, or separators-only value returns nil so call
// sites that branch on `if list == nil` keep distinguishing "no list" from
// "empty list". Entries surrounded by whitespace are trimmed before the
// empty-check, so "a, ,b" yields [a b], not [a " " b].
func SplitCommaList(key string) []string {
	raw := strings.TrimSpace(GetEnv(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// getEnvDuration reads a duration setting such as "90s" or "5m", falling back to
// def when the variable is unset, malformed, or non-positive. A zero or
// negative value would remove the deadline instead of tightening it, so it is
// treated as a typo rather than as an instruction to disable the guard.
func getEnvDuration(key string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(GetEnv(key))
	if raw == "" {
		return def
	}
	v, err := time.ParseDuration(raw)
	if err != nil || v <= 0 {
		return def
	}
	return v
}

// GetRemoteFileDownloadTimeout returns the default HTTP timeout for remote file downloads.
func GetRemoteFileDownloadTimeout() time.Duration {
	return getEnvDuration(EnvRemoteFileDownloadTimeout, 60*time.Second)
}

// SandboxArtifactBucket is the object-storage bucket that holds
// code-exec sandbox artifacts, served back through
// /api/v1/documents/artifact/<name>.
func SandboxArtifactBucket() string {
	if bucket := GetEnv(EnvSandboxArtifactBucket); bucket != "" {
		return bucket
	}
	return "sandbox-artifacts"
}

// SandboxArtifactContentTypes maps the sandbox-artifact file extensions
// the /api/v1/documents/artifact route serves to response content
// types. Artifact publication derives storage-name extensions from the
// same table so every published URL resolves to a servable type.
var SandboxArtifactContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".svg":  "image/svg+xml",
	".pdf":  "application/pdf",
	".csv":  "text/csv",
	".json": "application/json",
	".html": "text/html",
}

// IsLLMDebugEnabled reports whether LLM_DEBUG is set to a true boolean. Kept as
// a named entry point so call sites read by intent; it is a thin wrapper over
// GetEnvBool(EnvLLMDebug, false).
func IsLLMDebugEnabled() bool {
	return GetEnvBool(EnvLLMDebug, false)
}

// environment variables
const (
	EnvTensorrtDLAServer                 = "TENSORRT_DLA_SVR"
	EnvRAGFlowTTSCacheTTLSeconds         = "RAGFLOW_TTS_CACHE_TTL_SECONDS"
	EnvRerankTokenLimitMode              = "RERANK_TOKEN_LIMIT_MODE"
	EnvComponentExecTimeout              = "COMPONENT_EXEC_TIMEOUT"
	EnvDocEngine                         = "DOC_ENGINE"
	EnvMaxFileNumPerUser                 = "MAX_FILE_NUM_PER_USER"
	EnvMaxContentLength                  = "MAX_CONTENT_LENGTH"
	EnvMaxJSONContentLength              = "MAX_JSON_CONTENT_LENGTH"
	EnvMaxMultipartContentLength         = "MAX_MULTIPART_CONTENT_LENGTH"
	EnvMaxDocumentUploadSize             = "MAX_DOCUMENT_UPLOAD_SIZE"
	EnvRemoteFileDownloadTimeout         = "REMOTE_FILE_DOWNLOAD_TIMEOUT"
	EnvRAGFlowDictPath                   = "RAGFLOW_DICT_PATH"
	EnvDefaultSuperuserEmail             = "DEFAULT_SUPERUSER_EMAIL"
	EnvDefaultSuperuserNickname          = "DEFAULT_SUPERUSER_NICKNAME"
	EnvDefaultSuperuserPassword          = "DEFAULT_SUPERUSER_PASSWORD"
	EnvAdminDefaultPassword              = "ADMIN_DEFAULT_PASSWORD" // docker/.env alias of DEFAULT_SUPERUSER_PASSWORD
	EnvDBType                            = "DB_TYPE"
	EnvDevice                            = "DEVICE"
	EnvStorageImpl                       = "STORAGE_IMPL"
	EnvAgentRunAccessKeyID               = "AGENTRUN_ACCESS_KEY_ID"
	EnvAgentRunAccessKeySecret           = "AGENTRUN_ACCESS_KEY_SECRET"
	EnvAgentRunAccountID                 = "AGENTRUN_ACCOUNT_ID"
	EnvAgentRunRegion                    = "AGENTRUN_REGION"
	EnvAgentRunTemplateName              = "AGENTRUN_TEMPLATE_NAME"
	EnvAgentRunExecuteHost               = "AGENTRUN_EXECUTE_HOST"
	EnvAgentRunTimeout                   = "AGENTRUN_TIMEOUT"
	EnvE2BTemplate                       = "E2B_TEMPLATE"
	EnvE2BTemplateName                   = "E2B_TEMPLATE_NAME"
	EnvE2BTimeout                        = "E2B_TIMEOUT"
	EnvE2BAPIURL                         = "E2B_API_URL"
	EnvE2BAPIKey                         = "E2B_API_KEY"
	EnvE2BAccessToken                    = "E2B_ACCESS_TOKEN"
	EnvE2BDomain                         = "E2B_DOMAIN"
	EnvTenkiAPIKey                       = "TENKI_API_KEY"
	EnvTenkiAPIURL                       = "TENKI_API_URL"
	EnvTenkiImage                        = "TENKI_IMAGE"
	EnvTenkiTimeout                      = "TENKI_TIMEOUT"
	EnvTenkiAllowOutbound                = "TENKI_ALLOW_OUTBOUND"
	EnvKosa8APIKey                       = "KOSA8_API_KEY"
	EnvKosa8APIURL                       = "KOSA8_API_URL"
	EnvKosa8PythonTemplate               = "KOSA8_PYTHON_TEMPLATE"
	EnvKosa8NodeTemplate                 = "KOSA8_NODE_TEMPLATE"
	EnvKosa8Timeout                      = "KOSA8_TIMEOUT"
	EnvKosa8AllowInternet                = "KOSA8_ALLOW_INTERNET"
	EnvUCloudSandboxAPIKey               = "UCLOUD_SANDBOX_API_KEY"
	EnvUCloudSandboxRegion               = "UCLOUD_SANDBOX_REGION"
	EnvUCloudSandboxDomain               = "UCLOUD_SANDBOX_DOMAIN"
	EnvUCloudSandboxAPIURL               = "UCLOUD_SANDBOX_API_URL"
	EnvUCloudSandboxTemplate             = "UCLOUD_SANDBOX_TEMPLATE"
	EnvUCloudSandboxAllowInternetAccess  = "UCLOUD_SANDBOX_ALLOW_INTERNET_ACCESS"
	EnvUCloudSandboxInsecureHTTP         = "UCLOUD_SANDBOX_INSECURE_HTTP"
	EnvUCloudSandboxExecutionTimeout     = "UCLOUD_SANDBOX_EXECUTION_TIMEOUT"
	EnvUCloudSandboxTimeout              = "UCLOUD_SANDBOX_TIMEOUT"
	EnvUCloudSandboxMaxOutputBytes       = "UCLOUD_SANDBOX_MAX_OUTPUT_BYTES"
	EnvUCloudSandboxMaxArtifacts         = "UCLOUD_SANDBOX_MAX_ARTIFACTS"
	EnvUCloudSandboxMaxArtifactBytes     = "UCLOUD_SANDBOX_MAX_ARTIFACT_BYTES"
	EnvLocalPythonBin                    = "LOCAL_PYTHON_BIN"
	EnvLocalNodeBin                      = "LOCAL_NODE_BIN"
	EnvLocalWorkDir                      = "LOCAL_WORK_DIR"
	EnvLocalTimeout                      = "LOCAL_TIMEOUT"
	EnvLocalMaxMemoryMB                  = "LOCAL_MAX_MEMORY_MB"
	EnvLocalMaxOutputBytes               = "LOCAL_MAX_OUTPUT_BYTES"
	EnvLocalMaxArtifacts                 = "LOCAL_MAX_ARTIFACTS"
	EnvLocalMaxArtifactBytes             = "LOCAL_MAX_ARTIFACT_BYTES"
	EnvPath                              = "PATH"
	EnvOMPNumThreads                     = "OMP_NUM_THREADS"
	EnvOpenBLASNumThreads                = "OPENBLAS_NUM_THREADS"
	EnvMKLNumThreads                     = "MKL_NUM_THREADS"
	EnvVECLIBMaximumThreads              = "VECLIB_MAXIMUM_THREADS"
	EnvNumEXPRNumThreads                 = "NUMEXPR_NUM_THREADS"
	EnvXDGCacheHome                      = "XDG_CACHE_HOME"
	EnvOpenAIAPIKey                      = "OPENAI_API_KEY"
	EnvOpenAIBaseURL                     = "OPENAI_BASE_URL"
	EnvOpenAIModel                       = "OPENAI_MODEL"
	EnvLLMDebug                          = "LLM_DEBUG"
	EnvSandboxProviderType               = "SANDBOX_PROVIDER_TYPE"
	EnvSandboxExecutorManagerURL         = "SANDBOX_EXECUTOR_MANAGER_URL"
	EnvSandboxExecutorManagerTimeout     = "SANDBOX_EXECUTOR_MANAGER_TIMEOUT"
	EnvSandboxExecutorManagerAPIToken    = "SANDBOX_EXECUTOR_MANAGER_API_TOKEN"
	EnvSandboxBasePythonImage            = "SANDBOX_BASE_PYTHON_IMAGE"
	EnvSandboxBaseNodeJSImage            = "SANDBOX_BASE_NODEJS_IMAGE"
	EnvSandboxArtifactBucket             = "SANDBOX_ARTIFACT_BUCKET"
	EnvSSHHost                           = "SSH_HOST"
	EnvSSHPort                           = "SSH_PORT"
	EnvSSHUsername                       = "SSH_USERNAME"
	EnvSSHPassword                       = "SSH_PASSWORD"
	EnvSSHPrivateKey                     = "SSH_PRIVATE_KEY"
	EnvSSHPrivateKeyPath                 = "SSH_PRIVATE_KEY_PATH"
	EnvSSHPassphrase                     = "SSH_PASSPHRASE"
	EnvSSHPythonBin                      = "SSH_PYTHON_BIN"
	EnvSSHNodeBin                        = "SSH_NODE_BIN"
	EnvSSHWorkDir                        = "SSH_WORK_DIR"
	EnvSSHTimeout                        = "SSH_TIMEOUT"
	EnvSSHMaxOutputBytes                 = "SSH_MAX_OUTPUT_BYTES"
	EnvSSHMaxArtifacts                   = "SSH_MAX_ARTIFACTS"
	EnvSSHMaxArtifactBytes               = "SSH_MAX_ARTIFACT_BYTES"
	EnvSSHKnownHosts                     = "SSH_KNOWN_HOSTS"
	EnvTrinoUseTls                       = "TRINO_USE_TLS"
	EnvSSHEnableAPIURL                   = "SSH_ENABLE_API_URL"
	EnvAllowAnyHost                      = "ALLOW_ANY_HOST"
	EnvTavilyAPIKey                      = "TAVILY_API_KEY"
	EnvQueritAPIKey                      = "QUERIT_API_KEY"
	EnvDeepLAPIKey                       = "DEEPL_API_KEY"
	EnvQWeatherAPIKey                    = "QWEATHER_API_KEY"
	EnvJin10APIKey                       = "JIN10_API_KEY"
	EnvHome                              = "HOME"
	EnvUserProfile                       = "USERPROFILE"
	EnvHTTPProxy                         = "http_proxy"
	EnvHTTPSProxy                        = "https_proxy"
	EnvBatchSingle                       = "BATCH_SINGLE"
	EnvBatchCount                        = "BATCH_COUNT"
	EnvBatchLogLevel                     = "BATCH_LOG_LEVEL"
	EnvBatchCompareOnly                  = "BATCH_COMPARE_ONLY"
	EnvBatchCompareFilter                = "BATCH_COMPARE_FILTER"
	EnvBatchCompareCSV                   = "BATCH_COMPARE_CSV"
	EnvPYOCRSuffix                       = "PY_OCR_SUFFIX"
	EnvUpdateGolden                      = "UPDATE_GOLDEN"
	EnvBatchParityFilter                 = "BATCH_PARITY_FILTER"
	EnvBatchParityVariant                = "BATCH_PARITY_VARIANT"
	EnvBatchParityDataRoot               = "BATCH_PARITY_DATA_ROOT"
	EnvDumpCount                         = "DUMP_COUNT"
	EnvBatchCSV                          = "BATCH_CSV"
	EnvESTest                            = "ES_TEST"
	EnvESHost                            = "ES_HOST"
	EnvESUsername                        = "ES_USERNAME"
	EnvESPassword                        = "ES_PASSWORD"
	EnvESIndexPrefix                     = "ES_INDEX_PREFIX"
	EnvGiteeListModelsIntegration        = "GITEE_LIST_MODELS_INTEGRATION"
	EnvGiteeBaseUrl                      = "GITEE_BASE_URL"
	EnvGiteeAPIKey                       = "GITEE_API_KEY"
	EnvRAGFlowAPITiming                  = "RAGFLOW_API_TIMING"
	EnvInfinityURI                       = "INFINITY_URI"
	EnvDoclingServerURL                  = "DOCLING_SERVER_URL"
	EnvDoclingAPIKey                     = "DOCLING_API_KEY"
	EnvDoclingDoOCR                      = "DOCLING_DO_OCR"
	EnvDoclingPDFBackend                 = "DOCLING_PDF_BACKEND"
	EnvMineruAPIServer                   = "MINERU_APISERVER"
	EnvMineruAPIKey                      = "MINERU_API_KEY"
	EnvMineruBackend                     = "MINERU_BACKEND"
	EnvMineruServerURL                   = "MINERU_SERVER_URL"
	EnvMineruTimeout                     = "MINERU_TIMEOUT"
	EnvMonkeyOCRv2ServerURL              = "MONKEYOCRV2_SERVER_URL"
	EnvMonkeyOCRv2Timeout                = "MONKEYOCRV2_TIMEOUT"
	EnvXiaomiOCRAPIServer                = "XIAOMI_OCR_APISERVER"
	EnvXiaomiOCRServerURL                = "XIAOMI_OCR_SERVER_URL"
	EnvMonkeyOCRAPIServer                = "MONKEYOCR_APISERVER"
	EnvMonkeyOCROutputDir                = "MONKEYOCR_OUTPUT_DIR"
	EnvMonkeyOCRServerURL                = "MONKEYOCR_SERVER_URL"
	EnvMonkeyOCRBackend                  = "MONKEYOCR_BACKEND"
	EnvMonkeyOCRDeleteOutput             = "MONKEYOCR_DELETE_OUTPUT"
	EnvUnlimitedOCRServerURL             = "UNLIMITED_OCR_SERVER_URL"
	EnvUnlimitedOCRAPIServer             = "UNLIMITED_OCR_APISERVER"
	EnvUnlimitedOCRTimeout               = "UNLIMITED_OCR_TIMEOUT"
	EnvOpenDataLoaderAPIServer           = "OPENDATALOADER_APISERVER"
	EnvOpenDataLoaderAPIKey              = "OPENDATALOADER_API_KEY"
	EnvPaddleOCRBaseUrl                  = "PADDLEOCR_BASE_URL"
	EnvPaddleOCRAPIURL                   = "PADDLEOCR_API_URL"
	EnvPaddleOCRTimeout                  = "PADDLEOCR_TIMEOUT"
	EnvSOMarkBaseUrl                     = "SOMARK_BASE_URL"
	EnvSOMarkAPIKey                      = "SOMARK_API_KEY"
	EnvSOMarkImageFormat                 = "SOMARK_IMAGE_FORMAT"
	EnvSOMarkFormulaFormat               = "SOMARK_FORMULA_FORMAT"
	EnvSOMarkTableFormat                 = "SOMARK_TABLE_FORMAT"
	EnvSOMarkCSFormat                    = "SOMARK_CS_FORMAT"
	EnvSOMarkEnableTextCrossPage         = "SOMARK_ENABLE_TEXT_CROSS_PAGE"
	EnvSOMarkEnableTableCrossPage        = "SOMARK_ENABLE_TABLE_CROSS_PAGE"
	EnvSOMarkEnableTitleLevelRecognition = "SOMARK_ENABLE_TITLE_LEVEL_RECOGNITION"
	EnvSOMarkEnableInlineImage           = "SOMARK_ENABLE_INLINE_IMAGE"
	EnvSOMarkEnableTableImage            = "SOMARK_ENABLE_TABLE_IMAGE"
	EnvSOMarkEnableImageUnderstanding    = "SOMARK_ENABLE_IMAGE_UNDERSTANDING"
	EnvSOMarkKeepHeaderFooter            = "SOMARK_KEEP_HEADER_FOOTER"
	EnvSOMarkPollTimeout                 = "SOMARK_POLL_TIMEOUT"
	EnvTCADPAPIServerURL                 = "TCADP_APISERVER_URL"
	EnvTCADPAPIKey                       = "TCADP_API_KEY"
	EnvFirecrawlAPIKey                   = "FIRECRAWL_API_KEY"
	EnvFirecrawlAPIURL                   = "FIRECRAWL_API_URL"
	EnvFirecrawlMaxRetries               = "FIRECRAWL_MAX_RETRIES"
	EnvFirecrawlTimeout                  = "FIRECRAWL_TIMEOUT"
	EnvFirecrawlRelayTimeout             = "FIRECRAWL_RELAY_TIMEOUT"
	EnvRAGFlowSecretKey                  = "RAGFLOW_SECRET_KEY"
	EnvRAGFlowConnectorKey               = "RAGFLOW_CONNECTOR_KEY"
	EnvEnableRegister                    = "ENABLE_REGISTER"
	EnvDisablePasswordLogin              = "DISABLE_PASSWORD_LOGIN"
	EnvMinioHost                         = "MINIO_HOST"
	EnvMinioRegion                       = "MINIO_REGION"
	EnvMinioHealthPath                   = "MINIO_HEALTH_PATH"
	EnvLang                              = "LANG"
	EnvLanguage                          = "LANGUAGE"
	EnvChunkFeedbackEnabled              = "CHUNK_FEEDBACK_ENABLED"
	EnvChunkFeedbackWeighting            = "CHUNK_FEEDBACK_WEIGHTING"
	EnvComposeProfiles                   = "COMPOSE_PROFILES"
	EnvTEIModel                          = "TEI_MODEL"
	EnvTEIHost                           = "TEI_HOST"
	EnvTEIBaseURL                        = "TEI_BASE_URL"
	EnvRAGFlowConfDir                    = "RAGFLOW_CONF_DIR"
	EnvRAGProjectBase                    = "RAG_PROJECT_BASE"
	EnvRAGDeployBase                     = "RAG_DEPLOY_BASE"
	EnvRAGFlowTestEnvIntOrUnset          = "RAGFLOW_TEST_ENVINTOR_UNSET"
	EnvRAGFlowTestEnvIntOr               = "RAGFLOW_TEST_ENVINTOR"
	EnvRAGFlowTestEnvOr                  = "RAGFLOW_TEST_ENVOR"
	EnvRAGFlowTestEnvOrUnset             = "RAGFLOW_TEST_ENVOR_UNSET"
	EnvKeenableAPIURL                    = "KEENABLE_API_URL"
	EnvBoxWebOAuthRedirectURI            = "BOX_WEB_OAUTH_REDIRECT_URI"
	EnvGmailWebOAuthRedirectURI          = "GMAIL_WEB_OAUTH_REDIRECT_URI"
	EnvGoogleDriveWebOAuthRedirectURI    = "GOOGLE_DRIVE_WEB_OAUTH_REDIRECT_URI"

	// EnvExtractorConcurrency bounds concurrent chunk extraction jobs across
	// all Extractor invocations in one process.
	EnvExtractorConcurrency = "EXTRACTOR_CONCURRENCY"

	// EnvExtractorChatTimeout sets the Extractor LLM call timeout in seconds,
	// including retries and backoff. It does not apply to tag extraction.
	EnvExtractorChatTimeout = "EXTRACTOR_CHAT_TIMEOUT"

	// EnvVisionChatTimeout sets the per-image vision-model call timeout in
	// seconds for parser media enhancement. Local inference endpoints can need
	// far longer than the 30s default for one image.
	EnvVisionChatTimeout = "VISION_CHAT_TIMEOUT"

	// EnvDeepDocModelDir points the in-process (Go) DeepDoc backend at the
	// model snapshot (see common.DeepDocModelFiles); mirrors
	// the RAGFlow default model dir (internal/rag/res/deepdoc).
	EnvDeepDocModelDir = "DEEPDOC_MODEL_DIR"
	// EnvDeepDocDropScore overrides the confidence threshold below which the
	// in-process (Go) DeepDoc backend blanks recognized text while preserving
	// the real score. It defaults to 0.5, matching the historical DeepDoc
	// recognizer drop_score, so recognized text is blanked consistently.
	EnvDeepDocDropScore = "DEEPDOC_DROP_SCORE"
	// EnvDeepDocInferenceConcurrency bounds how many DeepDoc ONNX inference
	// Runs may be in flight at once. Each Run opens with max(1, N/K) intra-op
	// threads (N = EnvDeepDocInferenceCPUCores budget, K = this value), so the
	// total cores inference may occupy is at most N. It overrides the
	// ingestor.inference_concurrency config key and is itself overridden by the
	// --deepdoc-inference-concurrency CLI flag.
	EnvDeepDocInferenceConcurrency = "RAGFLOW_DEEPDOC_INFERENCE_CONCURRENCY"
	// EnvIngestorConcurrentWorkers bounds how many ingestion tasks the
	// ingestor runs in parallel (the NATS consumer worker count). It overrides
	// the ingestor.concurrent_workers config key and is itself overridden
	// by the --ingestor-concurrent-workers CLI flag.
	EnvIngestorConcurrentWorkers = "RAGFLOW_INGESTOR_CONCURRENT_WORKERS"
	// EnvIngestorPageConcurrency bounds how many pages of a single document are
	// parsed concurrently inside one ingestor worker. It overrides the
	// ingestor.page_concurrency config key and is itself overridden by the
	// --ingestor-page-concurrency CLI flag.
	EnvIngestorPageConcurrency = "RAGFLOW_INGESTOR_PAGE_CONCURRENCY"
	// EnvIngestorTier restricts which ingestion lanes an ingestor consumes
	// (high/medium/low). It is overridden by the --ingestor-tier CLI flag and
	// defaults to the default (low) lane when unset. The accepted values are
	// edition-specific: the community build accepts only the default lane, the
	// enterprise build accepts its full high/medium/low set.
	EnvIngestorTier = "RAGFLOW_INGESTOR_TIER"

	// EnvIngestorHost / EnvIngestorPort configure the ingestor control HTTP
	// endpoint. These live in the ingestor namespace, so no "control" prefix
	// is needed. Port 0 disables the endpoint.
	EnvIngestorHost = "RAGFLOW_INGESTOR_HOST"
	EnvIngestorPort = "RAGFLOW_INGESTOR_PORT"

	EnvFileSyncerHost = "RAGFLOW_SYNCER_HOST"
	EnvFileSyncerPort = "RAGFLOW_SYNCER_PORT"

	// EnvDeepDocInferenceCPUCores bounds the CPU-core budget N for DeepDoc
	// in-process inference (0 = all cores). It overrides the
	// ingestor.inference_cpu_cores config key and is itself overridden by the
	// --deepdoc-inference-cpu-cores CLI flag.
	EnvDeepDocInferenceCPUCores = "RAGFLOW_DEEPDOC_INFERENCE_CPU_CORES"

	// Media extraction limits. The parser media budget and the run media cache
	// read these per call: the per-image payload limit, the number of distinct
	// images one run may cache, and the total decoded bytes one run may cache.
	EnvMediaImageMaxBytes   = "RAGFLOW_MEDIA_IMAGE_MAX_BYTES"
	EnvMediaMaxImagesPerRun = "RAGFLOW_MEDIA_MAX_IMAGES_PER_RUN"
	EnvMediaMaxBytesPerRun  = "RAGFLOW_MEDIA_MAX_BYTES_PER_RUN"

	// Typed-decision model. Unset RAGFLOW_DECISION_DIR leaves the feature off:
	// every caller degrades to unfiltered behaviour, so a deployment without the
	// model directory is indistinguishable from one that never had the feature.
	EnvDecisionDir            = "RAGFLOW_DECISION_DIR"
	EnvDecisionSegmentTokens  = "RAGFLOW_DECISION_SEGMENT_TOKENS"
	EnvDecisionMaxSegments    = "RAGFLOW_DECISION_MAX_SEGMENTS"
	EnvDecisionMinProbability = "RAGFLOW_DECISION_HEAD_MIN_PROB"
	EnvDecisionBudgetMS       = "RAGFLOW_DECISION_HEAD_BUDGET_MS"
	// EnvDecisionHeadURL points at a local decision-head inference sidecar. Set it
	// when the graph runs
	// out of process; the ONNX Runtime linked into this binary is an ORT-format
	// minimal build that cannot load the exported .onnx at all.
	EnvDecisionHeadURL = "RAGFLOW_DECISION_HEAD_URL"
	// Which model-visible exits the sufficiency filter runs on. Deep read is the
	// original (and default) target; the snippet exit is opt-in because dropping
	// a locate hit costs the model an anchor it may have needed to deep-read at
	// all. Both default to their historical behaviour so a deployment that sets
	// only RAGFLOW_DECISION_DIR keeps filtering deep reads and nothing else.
	EnvDecisionFilterDeepRead = "RAGFLOW_DECISION_FILTER_DEEP_READ"
	EnvDecisionFilterSnippet  = "RAGFLOW_DECISION_FILTER_SNIPPET"
	// EnvNavSearchChapters switches chapter-level matching in the dataset
	// navigation tree search (GET /datasets/:id/navigation?keywords=...). On by
	// default: a document is also a hit when one of its structure chapters
	// matches. Off is the document-only search — one lexical query instead of
	// two, and no chapter rows read — for a deployment whose chapters are too
	// many for the extra query to stay cheap.
	EnvNavSearchChapters = "RAGFLOW_NAV_SEARCH_CHAPTERS"
	// EnvClaimSearch switches the claim-text retrieval leg: claim rows are searched
	// by their own text and the hits are UNIONED onto the anchored page. Off means
	// the page is the anchored claims only, which is the pre-existing behaviour.
	EnvClaimSearch = "RAGFLOW_CLAIM_SEARCH"
	// EnvClaimPage switches the claim evidence page itself. Off means the
	// prefetch serves the retrieved chunks as raw text instead of their claims:
	// the control arm for measuring what the claim artifact is worth, and an
	// escape hatch for a deployment whose ingestion has not compiled claims yet.
	EnvClaimPage = "RAGFLOW_CLAIM_PAGE"
	// EnvDecisionClaimFloor switches the claim exit's per-chunk floor and relative
	// threshold. On by default: the absolute threshold was fitted on a different
	// judge, so a correctly recalled claim can sit below it and be dropped.
	EnvDecisionClaimFloor = "RAGFLOW_DECISION_CLAIM_FLOOR"
	// EnvDecisionClaimJudgeCap bounds how many statements ONE claim page may send
	// to the judge. Unset means the built-in bound. The page is unbounded by
	// design; the judge cannot afford to be, and a rate-limited key trips its
	// breaker long before a 300-statement page is scored.
	EnvDecisionClaimJudgeCap = "RAGFLOW_DECISION_CLAIM_JUDGE_CAP"
	// EnvDecisionClaimMinProb is the P(relevant) a compiled statement must reach to
	// survive the claim exit. It is separate from EnvDecisionMinProb because a
	// statement is a single fact with a short quote, not a passage: the judge scores
	// the two shapes on different scales, so one threshold for both either drops
	// recalled statements or keeps noise.
	EnvDecisionClaimMinProb = "RAGFLOW_DECISION_CLAIM_MIN_PROB"
	// EnvDecisionFilterClaim switches the filter's third exit: compiled claims,
	// judged one statement at a time. On by default because the claim page is the
	// only model-visible block with no length bound of its own - a chunk's claim
	// set can cost more than the chunk it stands for, and this is what bounds it.
	EnvDecisionFilterClaim = "RAGFLOW_DECISION_FILTER_CLAIM"
	// EnvDecisionSnippetTools replaces the snippet filter's TOOL scope (comma
	// separated). Unset means the corpus-passage locate tools only;
	// search_metadata is never in scope because it returns no passages.
	EnvDecisionSnippetTools = "RAGFLOW_DECISION_FILTER_SNIPPET_TOOLS"
	// EnvDecisionWholeChunk switches the filter's judging window from judged
	// sub-segments to the whole passage, truncated at EnvDecisionWholeChunkTokens.
	// Off by default: the window is a calibration choice, so a deployment that
	// only sets RAGFLOW_DECISION_DIR keeps the window it was measured with.
	EnvDecisionWholeChunk       = "RAGFLOW_DECISION_WHOLE_CHUNK"
	EnvDecisionWholeChunkTokens = "RAGFLOW_DECISION_WHOLE_CHUNK_TOKENS"
	// EnvDecisionQuestionStyle selects what the filter ASKS the model: the contract's
	// trained sufficiency phrasing ("sufficiency", default) or the relevance
	// phrasing ("relevance"). The relevance set is out of the checkpoint's
	// training distribution, so it is an experiment knob, not a quality setting.
	EnvDecisionQuestionStyle = "RAGFLOW_DECISION_QUESTION_STYLE"

	// EnvDecisionKeepTopN exempts the first N passages of every result set from the
	// filter, so the model only shortens the TAIL of a ranking instead of
	// gating each passage on its own. 0 keeps the all-or-nothing behaviour.
	EnvDecisionKeepTopN = "RAGFLOW_DECISION_KEEP_TOP_N"
	// The decision-model backend. It replaces the local decision head with the
	// hosted decision API the head was distilled from, which is judged on the
	// SAME question shape (noul) and measured on the same 68 labelled passages:
	// relevance@0.15 gives precision 0.80 / recall 0.71 against the head's
	// 0.62 / 0.36, and unlike the head it reacts to a passage that says what is
	// missing (0.01 vs 0.94).
	//
	// EnvDecisionBackend selects the judge: "decision-api" replaces the head
	// everywhere the filter asks for a verdict. Empty keeps the default wording.
	EnvDecisionBackend = "RAGFLOW_DECISION_BACKEND"
	// EnvDecisionURL is the explicit System One endpoint; it has no default.
	EnvDecisionURL = "RAGFLOW_DECISION_URL"
	// EnvDecisionKey is the API key, sent as "Authorization: Bearer <key>".
	EnvDecisionKey = "RAGFLOW_DECISION_KEY"
	// EnvDecisionModel is the explicit model name; it has no default.
	EnvDecisionModel = "RAGFLOW_DECISION_MODEL"
	// EnvDecisionMinProb is the P(relevant) at or above which a passage is
	// kept. The default is the point measured on the labelled set, not a round
	// number: the API is deterministic (five identical calls returned the same
	// value to three decimals), so a fitted threshold is a stable one.
	EnvDecisionMinProb = "RAGFLOW_DECISION_MIN_PROB"
	// EnvDecisionMaxChars caps the passage text sent for judgement. The
	// calibration judged passages at 6000 characters.
	EnvDecisionMaxChars = "RAGFLOW_DECISION_MAX_CHARS"
	// EnvDecisionTimeoutMS bounds one judgement. On timeout the passage is
	// KEPT, like every other degraded path: a filter that cannot run must not
	// cost the caller its evidence.
	EnvDecisionTimeoutMS = "RAGFLOW_DECISION_TIMEOUT_MS"
	// EnvDecisionSnippetText selects what the locate exit judges: the chunk
	// BODY (default) or the rendered "snippet" window. The body is the unit the
	// threshold was fitted on and the unit the deep-read exit already uses; the
	// window is what the model is served, but for a truncated grep hit it is one
	// paragraph and for a BM25 preview hit it is the chunk's opening, so judging
	// it asks about an excerpt that may not hold the evidence.
	EnvDecisionSnippetText = "RAGFLOW_DECISION_SNIPPET_TEXT"
	// EnvDecisionConcurrency bounds how many judgements of one result set may be
	// in flight at once. The verdicts are independent — each one asks about a
	// different passage — so the only reason to serialise them is the upstream's
	// rate limit, and serialising them costs the whole sum of their latencies in
	// wall time. Set to 1 to get the old strictly-serial behaviour.
	EnvDecisionConcurrency = "RAGFLOW_DECISION_CONCURRENCY"
	// EnvDecisionBatch is how many passages go into ONE request. The endpoint
	// caps a request at 16 questions and each passage spends one question per
	// phrasing, so the effective value is min(this, 16/phrasings). Batching is
	// what the endpoint offers — one request answering several passages — not
	// client-side concurrency.
	EnvDecisionBatch = "RAGFLOW_DECISION_BATCH"
	// EnvDecisionPhrasings is how many wordings of the same relevance question
	// are asked per passage and averaged. Four is the calibrated setting and
	// what the 0.15 threshold was fitted on; lowering it admits phrasing noise
	// into the decision and requires re-fitting the threshold.
	EnvDecisionPhrasings = "RAGFLOW_DECISION_PHRASINGS"
	// EnvDecisionBreakerFailures is how many judgements may fail in a row before
	// the gate is switched OFF for a cooldown. A failed judgement keeps its
	// passage, so an unreachable judge cannot cost evidence — it costs the
	// timeout per passage, and a run that keeps paying it is the ungated
	// baseline with a much longer wall. 0 or 1 opens on the first failure.
	EnvDecisionBreakerFailures = "RAGFLOW_DECISION_BREAKER_FAILURES"
	// EnvDecisionBreakerCooldownMS is how long the gate stays off before one
	// probe is let through. A probe that succeeds closes the breaker; one that
	// fails re-opens it and restarts the cooldown.
	EnvDecisionBreakerCooldownMS = "RAGFLOW_DECISION_BREAKER_COOLDOWN_MS"
	// EnvAgenticServeOnce makes a passage's BODY reach the model once per run:
	// a later fetch of the same text emits the passage's identity and handle
	// only. Off by default — the model must be able to tell a stub from a loss.
	EnvAgenticServeOnce = "RAGFLOW_AGENTIC_SERVE_ONCE"
	// EnvAgenticMaxIterations caps the ReAct loop per run. The compiled default
	// is 120, which no measured run ever reached (the worst observed was 30
	// turns), so it never bounded anything: measured questions spread from 3 to
	// 30 turns and the tail dominates the run's tokens. Reaching the cap is not
	// an error — the run falls back to synthesizing an answer from the evidence
	// already gathered — so lowering it truncates a still-productive search and
	// trades answer quality for a bounded tail. 0 keeps the compiled default.
	EnvAgenticMaxIterations = "RAGFLOW_AGENTIC_MAX_ITERATIONS"
	// EnvAgenticTokenBudget is the per-run token ceiling: once a run's model
	// calls have spent this many tokens, the run stops and answers from the
	// evidence it already has. 0 disables it.
	//
	// The default is 500k because that is the gap the measurements show: across
	// the recorded runs an ordinary question spends 84-229k, while a runaway one
	// spends 1.4-2.2M for the same single answer. 500k sits above every ordinary
	// question and below every runaway one, so it bounds the tail without
	// touching the body of the distribution.
	EnvAgenticTokenBudget = "RAGFLOW_AGENTIC_TOKEN_BUDGET"

	// EnvCompiledServe switches the corpus-passage SERVE PATH: after a locate
	// recall (grep/bm25/semantic/search_chunks) the model is normally shown the
	// recalled chunk's raw text; this knob replaces that text with the corpus's
	// KNOWLEDGE-COMPILED products (entity/relation descriptions, RAPTOR tree
	// summaries, …) that are DERIVED FROM those chunks via source_chunk_ids
	// lineage.
	//
	//   - "off"   (default): unchanged behaviour — raw snippet/body is served,
	//     the decision sufficiency filter runs as configured.
	//   - "only" : locate exit serves compiled products only (raw snippet is
	//     withheld); the deep-read exit (list_chunks) also serves the requested
	//     chunks' compiled products. A chunk with no compiled derivative falls
	//     back to its raw text (logged) so the run never sees an empty result.
	//   - "first" : locate exit serves compiled products PLUS the chunk handles
	//     and a deep-read hint — the model reads the compiled products first and
	//     falls back to list_chunks (raw body, decision filter as baseline) only
	//     when it needs more. The deep-read exit is unchanged.
	EnvCompiledServe = "RAGFLOW_COMPILED_SERVE"
	// EnvCompiledServeTopN caps how many compiled products one locate/deep-read
	// result set may present. Default 12: a compiled product is one
	// entity/summary paragraph, far shorter than a chunk, so a dozen fit in the
	// space of one or two raw passages.
	EnvCompiledServeTopN = "RAGFLOW_COMPILED_SERVE_TOP_N"
	// EnvCompiledServeKinds restricts which compile_kwd kinds are served
	// (comma-separated). Unset means every present kind except the "*" junk rows
	// and dataset_nav metadata; per-run kinds are probed from the bound datasets
	// by the compiled-knowledge tools, but here we keep it explicit so an arm can
	// be narrowed (e.g. "tree,graph") without a recompile.
	EnvCompiledServeKinds = "RAGFLOW_COMPILED_SERVE_KINDS"
	// EnvCompiledServeTypes restricts the served rows to these entity_type_kwd
	// values. Claim rows carry compile_kwd=tree exactly like tree nodes, so KINDS
	// alone cannot separate them; TYPES=claim is what turns this path into claim
	// serving. Unset keeps every type, i.e. the previous behaviour.
	EnvCompiledServeTypes = "RAGFLOW_COMPILED_SERVE_TYPES"
	// EnvCompiledServeScope overrides which locate tools feed compiled products
	// (comma-separated tool names). Unset = the corpus-passage locate tools only;
	// web_search is NEVER in scope because its hits carry no corpus document with
	// a source_chunk_ids linkage.
	EnvCompiledServeScope = "RAGFLOW_COMPILED_SERVE_SCOPE"

	// Adaptive chapter splitter settings for large PDF documents.
	EnvEnableAdaptiveChapterSplit = "PARSER_ENABLE_ADAPTIVE_CHAPTER_SPLIT"
	EnvChapterSplitThreshold      = "PARSER_CHAPTER_SPLIT_THRESHOLD"
	EnvChapterMinPages            = "PARSER_CHAPTER_MIN_PAGES"
	EnvChapterMaxPages            = "PARSER_CHAPTER_MAX_PAGES"
	EnvChapterConcurrency         = "PARSER_CHAPTER_CONCURRENCY"

	// Memory ingestion.
	// EnvMemoryIngestWriteTopics enables writing topic rows during extraction.
	// Defaults to false.
	EnvMemoryIngestWriteTopics = "RAGFLOW_MEMORY_INGEST_WRITE_TOPICS"
	// EnvMemoryIngestWriteTranscript enables storing transcript chunks for memories
	// with extraction enabled. Defaults to false.
	EnvMemoryIngestWriteTranscript = "RAGFLOW_MEMORY_INGEST_WRITE_TRANSCRIPT"
	// EnvMemoryIngestMaxMemoryIDs limits distinct target memories per write request.
	// Defaults to 16.
	EnvMemoryIngestMaxMemoryIDs = "RAGFLOW_MEMORY_INGEST_MAX_MEMORY_IDS"
	// EnvMemoryIngestMaxBatchTurns limits conversation turns per write request.
	// Defaults to 200.
	EnvMemoryIngestMaxBatchTurns = "RAGFLOW_MEMORY_INGEST_MAX_BATCH_TURNS"
	// EnvMemoryIngestMaxBatchChars caps the combined length of user inputs and agent
	// responses per request. Defaults to 768000 Unicode code points.
	EnvMemoryIngestMaxBatchChars = "RAGFLOW_MEMORY_INGEST_MAX_BATCH_CHARS"
	// EnvMemoryIngestWindowChars limits each extraction window and transcript chunk
	// to 3000 Unicode code points by default.
	EnvMemoryIngestWindowChars = "RAGFLOW_MEMORY_INGEST_WINDOW_CHARS"
	// EnvMemoryIngestEarlierContextChars caps prior conversation context at 6000
	// Unicode code points by default. Set to zero to skip the lookup.
	EnvMemoryIngestEarlierContextChars = "RAGFLOW_MEMORY_INGEST_EARLIER_CONTEXT_CHARS"

	// Memory retrieval.
	// EnvMemoryRetrievalArmCandidateCap limits candidates fetched per recall arm.
	// Defaults to 120.
	EnvMemoryRetrievalArmCandidateCap = "RAGFLOW_MEMORY_RETRIEVAL_ARM_CANDIDATE_CAP"
	// EnvMemoryRetrievalFusionPoolCap limits candidates retained after combining
	// recall arms. Defaults to 300.
	EnvMemoryRetrievalFusionPoolCap = "RAGFLOW_MEMORY_RETRIEVAL_FUSION_POOL_CAP"
	// EnvMemoryRetrievalRerankPoolCap limits candidates sent to the reranker.
	// Defaults to 300 and must not exceed the fusion pool cap.
	EnvMemoryRetrievalRerankPoolCap = "RAGFLOW_MEMORY_RETRIEVAL_RERANK_POOL_CAP"

	// Memory consolidation.
	// EnvMemoryConsolidationBatchSize limits source rows loaded per consolidation
	// pass. Defaults to 200.
	EnvMemoryConsolidationBatchSize = "RAGFLOW_MEMORY_CONSOLIDATION_BATCH_SIZE"
	// EnvMemoryConsolidationMergeBatchSize limits source rows per merge request.
	// Defaults to 12 and must not exceed the consolidation batch size.
	EnvMemoryConsolidationMergeBatchSize = "RAGFLOW_MEMORY_CONSOLIDATION_MERGE_BATCH_SIZE"
	// EnvMemoryConsolidationObservationScan limits recent observations scanned
	// before selecting a merge group. Defaults to 300.
	EnvMemoryConsolidationObservationScan = "RAGFLOW_MEMORY_CONSOLIDATION_OBSERVATION_SCAN"
	// EnvMemoryConsolidationObservationLimit limits observations selected from the
	// recent scan. Defaults to 60 and must not exceed the scan limit.
	EnvMemoryConsolidationObservationLimit = "RAGFLOW_MEMORY_CONSOLIDATION_OBSERVATION_LIMIT"

	// Memory graph.
	// EnvMemoryGraphWriteLinks enables automatic writes of temporal, semantic and
	// causal links during extraction. Defaults to false.
	EnvMemoryGraphWriteLinks = "RAGFLOW_MEMORY_GRAPH_WRITE_LINKS"
	// EnvMemoryGraphEntityCandidateScan limits candidate entities examined when
	// resolving a name. Defaults to 200.
	EnvMemoryGraphEntityCandidateScan = "RAGFLOW_MEMORY_GRAPH_ENTITY_CANDIDATE_SCAN"
	// EnvMemoryGraphEntityMentionLimit limits distinct source message IDs stored per
	// entity. Defaults to 200.
	EnvMemoryGraphEntityMentionLimit = "RAGFLOW_MEMORY_GRAPH_ENTITY_MENTION_LIMIT"

	// Memory answer.
	// EnvMemoryAnswerMaxContextTokens caps the retrieved context sent to the answer
	// model. Defaults to 16384 tokens with a minimum of 8.
	EnvMemoryAnswerMaxContextTokens = "RAGFLOW_MEMORY_ANSWER_MAX_CONTEXT_TOKENS"

	// Memory diagnostics.
	// EnvMemoryTraceDir sets the local directory for retrieval and answer traces. An
	// empty value disables tracing.
	EnvMemoryTraceDir = "RAGFLOW_MEMORY_TRACE_DIR"
)

// EnvLLMHTTPResponseHeaderTimeout bounds how long an outbound provider call may
// wait for response headers. An endpoint that accepts the connection and then
// never answers otherwise blocks each retry attempt for the full client default
// (20m), so retries consume wall time instead of retrying. It applies to the
// shared provider clients: the SSRF client, the scheme-safe client, and the MWS
// transport. Clients that set one overall timeout instead, such as the
// MonkeyOCRv2 document-parser request, keep that timeout and do not read this
// value.
// The value is a Go duration ("45s", "5m"), read when a client is built.
// Unset, malformed, or non-positive keeps the client default.
const EnvLLMHTTPResponseHeaderTimeout = "LLM_HTTP_RESPONSE_HEADER_TIMEOUT"

// DeepDocModelFiles is the single source of truth for the weights the
// in-process (Go) DeepDoc backend requires to serve. The Go backend consumes
// the FlatBuffer (.ort) serialization — the static ONNX Runtime build linked
// into the Go binary supports .ort only, not the protobuf .onnx format, so
// this slice must NOT re-add the .onnx names; it is the Go presence check,
// not a shared list.
// cmd/ resolves the model directory against it; the native analyzer validates
// file presence against it via HasModelFiles. Order is insignificant (callers
// do set-membership checks); keep it stable so logs and diffs stay readable.
//
// External consumers that re-list these names must stay in sync:
//   - deps/download_deps.py re-lists them as DEEPDOC_MODEL_FILES
//     (it fetches the files one by one, so it MUST be edited by hand when this
//     slice changes);
var DeepDocModelFiles = []string{
	"det.ort",
	"layout.ort",
	"tsr.ort",
	"rec.ort",
	"ocr.res",
}

// HasModelFiles reports whether dir contains every file listed in
// DeepDocModelFiles. It is the single presence check shared by the server
// (cmd/ragflow_server.go) and the in-process analyzer (infnative:
// NewAnalyzer / canServe); those call sites must not re-roll this loop.
func HasModelFiles(dir string) bool {
	for _, f := range DeepDocModelFiles {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return false
		}
	}
	return true
}

// DeepDocModelDir resolves the directory holding the in-process (Go) DeepDoc
// weights. It is the single source of truth shared by the DeepDoc server boot
// path and any runtime probe (e.g. the /system/doc-analyzers availability
// check) so the two never disagree about where the weights live.
//
// Resolution order:
//  1. the explicit DEEPDOC_MODEL_DIR env, when set;
//  2. the first MODEL_ASSETS_DIR candidate that actually contains the
//     required weights (see HasModelFiles / DeepDocModelFiles);
//  3. the directory a packaged app ships next to its executable — the only
//     layout that exists when the app is launched from Finder, which has no
//     useful working directory;
//  4. the repo-default internal/rag/res/deepdoc layout;
//  5. as a last resort the canonical default, so a missing-weights error
//     message points at the conventional location.
func DeepDocModelDir() string {
	if v := strings.TrimSpace(GetEnv(EnvDeepDocModelDir)); v != "" {
		return v
	}
	wd, _ := os.Getwd()
	candidates := append([]string(nil), ModelAssetCandidates("huggingface.co/InfiniFlow/deepdoc")...)
	candidates = append(candidates, packagedDeepDocModelDirs()...)
	candidates = append(candidates,
		filepath.Join(wd, "internal", "rag", "res", "deepdoc"),
		filepath.Join(wd, "huggingface.co", "InfiniFlow", "deepdoc"),
	)
	for _, c := range candidates {
		if HasModelFiles(c) {
			return c
		}
	}
	return filepath.Join(wd, "internal", "rag", "res", "deepdoc")
}

// packagedDeepDocModelDirs lists the model directories a packaged app ships,
// resolved from the executable: beside it on Windows and Linux, or two levels up
// inside a macOS bundle, where Contents/Resources/binaries/<engine> has the
// weights at Contents/Resources/deepdoc.
func packagedDeepDocModelDirs() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	exeDir := filepath.Dir(exe)
	return []string{
		filepath.Join(exeDir, "deepdoc"),
		filepath.Join(exeDir, "..", "deepdoc"),
		filepath.Join(exeDir, "..", "..", "deepdoc"),
	}
}

// DeepDocORTVersion is the onnxruntime native release the in-process (Go)
// DeepDoc backend is built and tested against (e.g. "1.29.0"). It is ONE OF
// TWO raw version declarations that must stay equal (the other is
// ARG ORT_VERSION in Dockerfile) — NOT a single source of truth. The
// download URL and extracted dir name are built from those ORT_VERSION
// constants, not from this one. The Go binding
// (github.com/infiniflow/onnxruntime_go, the org mirror of yalue/onnxruntime_go)
// and the pip onnxruntime== pin must
// track this MINOR version: the binding uses its own release numbering
// (v1.29.0 <-> ORT 1.29.x) and is ABI-compatible with this native release on
// the same minor line. ONNX Runtime is linked statically (libonnxruntime.a),
// so there is no .so / SONAME at runtime.
//
// To bump ORT, the two Go-side native pins above must change together
// (drift breaks the static link or the runtime OrtGetApiBase lookup):
//   - DeepDocORTVersion (here, Go)
//   - ARG ORT_VERSION in Dockerfile
//
// The dev downloader tools/scripts/download_dev_deps.py carries its own copy of
// ORT_VERSION used only to fetch the matching infiniflow/ragflow-build release;
// build.sh no longer greps it, so the Docker build needs no extra COPY of the
// script. Keep all three (this, Dockerfile ARG, the downloader) on the same
// version when bumping.
//
// Separately, keep these on the same ORT minor line but version them
// independently of the Go native lib (see pyproject.toml / development.md):
//   - the onnxruntime== / onnxruntime-gpu== pins in pyproject.toml (Python side)
//   - the onnxruntime_go binding minor in go.mod.
const DeepDocORTVersion = "1.29.0"

// EnvDeepDocEEModelDir is the sole source of the standalone DeepDoc server's
// weight directory. It is intentionally edition-scoped (no RAGFLOW prefix) so
// the standalone deployment is configured independently of the shared config.
const EnvDeepDocEEModelDir = "DEEPDOC_EE_MODEL_DIR"

// Adaptive-K tunables for the DeepDoc inference gate. Kept here so every
// layer shares one definition of each key rather than duplicating env names.
const (
	EnvDeepDocKPerRunMB     = "RAGFLOW_DEEPDOC_K_VRAM_PER_RUN_MB"
	EnvDeepDocKWeightsMB    = "RAGFLOW_DEEPDOC_K_WEIGHTS_MB"
	EnvDeepDocKMax          = "RAGFLOW_DEEPDOC_K_MAX"
	EnvDeepDocKMode         = "RAGFLOW_DEEPDOC_K_MODE"
	EnvDeepDocGPUMemLimitMB = "RAGFLOW_DEEPDOC_GPU_MEM_LIMIT_MB"
)
