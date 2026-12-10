---
sidebar_position: 0
slug: /configurations
sidebar_custom_props: {
  categoryIcon: LucideCog
}
---
# Configuration

Configuration reference for deploying the Go implementation of RAGFlow with Docker Compose.

## Guidelines

The Go Docker deployment uses the following files:

- [.env](https://github.com/infiniflow/ragflow/blob/main/docker/.env): Defines the Docker image, service profiles, published ports, credentials, and other deployment environment variables.
- [service_conf.yaml.template](https://github.com/infiniflow/ragflow/blob/main/docker/service_conf.yaml.template): Defines the configuration consumed by the Go services. The container generates `service_conf.yaml` from this template and substitutes its environment variables during startup.
- [docker-compose.yml](https://github.com/infiniflow/ragflow/blob/main/docker/docker-compose.yml): Starts the Go RAGFlow service together with the dependencies selected through Compose profiles.
- [docker-compose-base.yml](https://github.com/infiniflow/ragflow/blob/main/docker/docker-compose-base.yml): Defines shared dependencies such as the document engine, metadata database, MinIO, Kvrocks, NATS, and ClickHouse.

To change the public HTTP or HTTPS port, update `SVR_WEB_HTTP_PORT` or `SVR_WEB_HTTPS_PORT` in **docker/.env**. Their defaults are `80` and `443`.

:::tip NOTE
Updates to the above configurations require a reboot of all containers to take effect:

```bash
docker compose --env-file docker/.env -f docker/docker-compose.yml up -d
```

:::

## Docker Compose

- **docker-compose.yml**
  Starts the Go RAGFlow service and selects the required dependency profiles.
- **docker-compose-base.yml**
  Defines the shared dependency services used by the selected document engine, metadata database, object storage, cache, queue, and analytical storage.

## Service architecture

- **Source:** [infiniflow/ragflow@848d5d4](https://github.com/infiniflow/ragflow/tree/848d5d4e98a37a0f7978b9f0fe76e338d53a9f55) · `docker/docker-compose.yml`, `docker/docker-compose-base.yml`
- **Made with:** The SVG diagrams were drawn with IceShore, an architecture diagram tool, from a description an AI wrote after reading this project's code. They are not generated within this repository; the tables are plain Markdown and can be edited directly.

RAGFlow is software that ingests your own documents (PDFs, Word files, spreadsheets), splits them into searchable chunks and lets AI answer questions grounded in them, with citations (RAG: retrieval-augmented generation).
It shows RAGFlow deployed with Docker Compose using the default profiles (elasticsearch, cpu, metadata-mysql), with six services: ragflow-cpu, es01 (Elasticsearch), mysql, minio, kvrocks and nats.
Inside ragflow-cpu, nginx runs alongside one Go process (ragflow_server).
On start it migrates the database, then runs the admin server, API server, ingestion worker, data source sync and chat channel service (chatter) together in that one process.
The document engine can be replaced with OpenSearch, Infinity, SereneDB, OceanBase, seekdb, openGauss or Vastbase; the diagram shows Elasticsearch.
sandbox-executor-manager (code execution), tei-cpu (embedding model), kibana, jaeger and clickhouse are not drawn: the default profiles do not start them.
Traffic inside the container (nginx and chatter to the API server, nginx to the admin server) is not drawn.

![Overview](./images/service-architecture-overview.svg)

### Parsing and ingesting documents (Parse)

- **Trigger:** Message · HTTP :80 · RAGFlow users → `ragflow-cpu`
- **Steps:** 18

A user clicks "Parse" (UI: POST /api/v1/documents/ingest; HTTP API and SDK: /api/v1/datasets/\{dataset_id\}/documents/parse).
The API server creates an ingestion_task in MySQL and queues it on the NATS stream RAGFLOW_TASKS.
The ingestion worker in ragflow_server parses the file from MinIO with DeepDoc, chunks and embeds it and writes to Elasticsearch.
Status and stops: MySQL; progress and partial results: kvrocks.
A re-parse may delete old chunks and images first.

**T** (Trigger) marks the call that starts this use case. The numbers 1, 2, … label the other calls; they are not necessarily the order in which the calls happen. The table below lists the same calls.

![Parsing and ingesting documents (Parse)](./images/service-architecture-document-parse.svg)

#### Processing flow

| # | From → To | Title | Port |
|---|---|---|---|
| T | RAGFlow users → `ragflow-cpu` | Message trigger | 80 |
| 1 | `ragflow-cpu` → `mysql` | MySQL (ingestion_task) | 3306 |
| 2 | `ragflow-cpu` → `nats` | NATS (RAGFLOW_TASKS) | 4222 |
| 3 | `ragflow-cpu` → `es01` | Elasticsearch (delete old chunks) | 9200 |
| 4 | `ragflow-cpu` → `minio` | MinIO (delete chunk images) | 9000 |
| 5 | `ragflow-cpu` → `nats` | NATS (notify.kc.workers) | 4222 |
| 6 | `nats` → `ragflow-cpu` | Ingestion worker (pulls from NATS on 4222) | 4222 |
| 7 | `ragflow-cpu` → `mysql` | MySQL (progress) | 3306 |
| 8 | `ragflow-cpu` → `minio` | MinIO (original file) | 9000 |
| 9 | `ragflow-cpu` → Model APIs (LLM, embedding, rerank; port set by the provider URL) | Embedding model | 443 |
| 10 | `ragflow-cpu` → `es01` | Elasticsearch (ragflow_&lt;tenant&gt;) | 9200 |
| 11 | `ragflow-cpu` → `minio` | MinIO (chunk images) | 9000 |
| 12 | `ragflow-cpu` → `kvrocks` | kvrocks (progress, intermediate results) | 6379 |
| 13 | `ragflow-cpu` → `nats` | NATS (notify.kc.workers) | 4222 |
| 14 | `ragflow-cpu` → `mysql` | MySQL (knowledge_compile_docs_backlog) | 3306 |
| 15 | `nats` → `ragflow-cpu` | Knowledge compilation (subscribes on NATS 4222) | 4222 |
| 16 | `ragflow-cpu` → `mysql` | MySQL (compilation backlog) | 3306 |
| 17 | `ragflow-cpu` → Model APIs (LLM, embedding, rerank; port set by the provider URL) | LLM, embedding (compilation) | 443 |
| 18 | `ragflow-cpu` → `es01` | Elasticsearch (compilation output) | 9200 |

- **T.** One call per parse request: POST /api/v1/documents/ingest (run=1) from the UI, or POST /api/v1/datasets/\{dataset_id\}/documents/parse from the HTTP API and SDK.
- **1.** Creates ingestion_task and pipeline_operation_log rows and, after queuing, marks the task SCHEDULED and logs it to ingestion_task_log.
- **2.** Publishes the task ID on subject tasks.RAGFLOW (retention: work queue; storage: file).
- **3.** Only when re-parsing with the option to delete existing chunks: before queuing, removes the document's chunks and generated products from ragflow_&lt;tenant&gt;.
- **4.** Under the same condition, removes the document's chunk images from the dataset bucket.
- **5.** Under the same condition, and only when the document has knowledge compilation output, appends the deletion to the MySQL backlog and tells the compilation workers on the core NATS subject notify.kc.workers.
- **6.** Delivers the task to the ingestion worker. The arrow shows the message delivery: the worker connects to NATS on port 4222 and pulls tasks through the fixed-name pull consumer RAGFLOW_CONSUMER (explicit ack; at most 16 delivery attempts, including the first).
- **7.** Marks the task as running and writes document progress, chunk and token counts, and logs; it also reads the pipeline DSL from MySQL, and reads the task status every 0.5 seconds to see whether a stop was requested.
- **8.** Reads the document from the bucket named after the dataset ID (documents linked from File are read from the bucket named after the folder ID).
- **9.** Sends chunks in batches to the embedding model set on the dataset. Depending on settings, it also calls LLMs for keywords, questions, summaries, image descriptions, RAPTOR and knowledge graphs.
- **10.** Writes chunks and vectors with _bulk; document metadata goes to ragflow_doc_meta_&lt;tenant&gt;.
- **11.** Puts figure and table images in the dataset bucket under the chunk ID.
- **12.** Keeps a per-step progress snapshot that the API server reads (ingest:progress:&lt;pipeline_log_id&gt;, expires after 24 hours), the run status mark (agent:run:*), per-chunk model results (so a retry does not call the models again) and images passed between steps; the last two are removed when the task finishes successfully; after a failure they stay for a retry until they expire (7 days for model results, 24 hours for images). Stop requests are read from MySQL, not kvrocks.
- **13.** After appending the parsed document to the MySQL backlog, sends the dataset ID on the core NATS subject notify.kc.workers (not JetStream; nothing is stored) to wake the knowledge compilation workers (tree, structure, wiki, mind map). Only when the dataset uses compilation.
- **14.** Appends the document to the compilation backlog table.
- **15.** The compilation worker inside the ingestion worker receives the notification through its subscription to the core NATS subject notify.kc.workers (the arrow shows the message delivery; the worker connects to NATS on port 4222). It also polls the backlog when no notification arrives.
- **16.** Moves one dataset's worth of work from the backlog (knowledge_compile_docs_backlog) to knowledge_compile_docs_inflight, and clears it when done.
- **17.** Has the LLM write summaries, structure and wiki pages, and embeds the results with the embedding model.
- **18.** Writes the rebuilt artifacts to the document engine.

### Talking to a chat assistant

- **Trigger:** Session · HTTP :80 · RAGFlow users → `ragflow-cpu`
- **Steps:** 5

A user asks a chat assistant under "Chat" (POST /api/v1/chat/completions, SSE).
The API server keeps the conversation in MySQL, turns the question into a vector with the embedding model, searches the Elasticsearch index ragflow_&lt;tenant&gt; by full text and vector, and optionally reorders the hits with a rerank model.
The LLM answers from those chunks, with citations.
Depending on settings it also uses web search (if the user turns it on) and the knowledge graph.

**T** (Trigger) marks the call that starts this use case. The numbers 1, 2, … label the other calls; they are not necessarily the order in which the calls happen. The table below lists the same calls.

![Talking to a chat assistant](./images/service-architecture-assistant-chat.svg)

#### Processing flow

| # | From → To | Title | Port |
|---|---|---|---|
| T | RAGFlow users → `ragflow-cpu` | Session trigger | 80 |
| 1 | `ragflow-cpu` → `mysql` | MySQL (dialog, conversation) | 3306 |
| 2 | `ragflow-cpu` → Model APIs (LLM, embedding, rerank; port set by the provider URL) | Embedding model | 443 |
| 3 | `ragflow-cpu` → `es01` | Elasticsearch (ragflow_&lt;tenant&gt;) | 9200 |
| 4 | `ragflow-cpu` → Model APIs (LLM, embedding, rerank; port set by the provider URL) | LLM (answer generation) | 443 |
| 5 | `ragflow-cpu` → Tavily (web search) | Tavily (web search) | 443 |

- **T.** Browser use of the Chat pages.
- **1.** Reads the assistant (dialog) and conversation, and stores questions, answers and citations in conversation_message.
- **2.** Turns the question into a vector; when the assistant has a rerank model, a second call reorders the hits.
- **3.** Searches by full text and vector (KNN); may query again to expand child chunks.
- **4.** Calls the LLM for question rewriting, keyword extraction and the streamed answer.
- **5.** Only when the assistant has a web search provider set (Tavily by default; others such as Brave, Exa and Perplexity can be chosen; all except You.com and AnySearch need a key) and the user turns on web search for the question, searches the web with the question (embedded chat does the same; the OpenAI-compatible endpoint and chat channels do not send this switch).

## Docker Environment Variables

The [.env](https://github.com/infiniflow/ragflow/blob/main/docker/.env) file contains the environment variables for the Go Docker deployment.

### Metadata Database

- `DB_TYPE`
  The business metadata database type. Defaults to `mysql`. Set it to `oceanbase` when connecting to OceanBase through its MySQL-compatible protocol.
- `METADATA_DB_PROFILE`
  The Compose profile for the metadata database. Defaults to `mysql`.

### Elasticsearch

- `STACK_VERSION`
  The version of Elasticsearch. Defaults to `8.11.3`.
- `ES_PORT`
  The port used to expose the Elasticsearch service to the host machine, allowing **external** access to the service running inside the Docker container. Defaults to `1200`.
- `ELASTIC_PASSWORD`
  The password for Elasticsearch.

### Kibana

- `KIBANA_PORT`
  The port used to expose the Kibana service to the host machine, allowing **external** access to the service running inside the Docker container. Defaults to `6601`.

### Resource Management

- `MEM_LIMIT`
  The maximum memory available to each Compose service that applies this limit. It is a per-container upper limit, not the minimum host memory, the total memory reserved by RAGFlow, or a guarantee that every container consumes this amount. The default is `8073741824` bytes, approximately `7.52 GiB` (`8.07 GB`).

### MySQL

- `MYSQL_PASSWORD`
  The password for MySQL.
- `MYSQL_PORT`
  The MySQL port published on the Docker host. Defaults to `3306`. RAGFlow containers connect to MySQL on port `3306`.
- `MYSQL_MAX_PACKET`
  The maximum MySQL communication packet size in bytes. Defaults to `1073741824` bytes (`1 GiB`). Keep the MySQL server's `max_allowed_packet` setting compatible when using an external database.
- `MYSQL_TLS_CA_FILE`
  The path to a PEM CA bundle used to verify the MySQL server certificate when `MYSQL_TLS=custom`.

### MinIO

RAGFlow utilizes MinIO as its object storage solution, leveraging its scalability to store and manage all uploaded files.

- `MINIO_CONSOLE_PORT`
  The port used to expose the MinIO console interface to the host machine, allowing **external** access to the web-based console running inside the Docker container. Defaults to `9001`.
- `MINIO_PORT`
  The port used to expose the MinIO API service to the host machine, allowing **external** access to the MinIO object storage service running inside the Docker container. Defaults to `9000`.
- `MINIO_USER`
  The username for MinIO.
- `MINIO_PASSWORD`
  The password for MinIO.

### Kvrocks

Kvrocks provides the Redis-compatible cache. It is separate from the NATS JetStream message queue.

- `KVROCKS_HOST`
  The hostname used by the Go services. Keep the default `kvrocks` when using the provided Compose deployment.
- `KVROCKS_PORT`
  The host port mapped to the Kvrocks container port `6379`. Defaults to `6379`.
- `REDIS_PASSWORD`
  The password used to access Kvrocks through its Redis-compatible protocol.

:::tip NOTE
Kvrocks holds the secret key that signs login tokens (when none is configured), the agent-run lease, distributed locks, and the media cache used during ingestion. The lease, the locks, and the media cache use Lua scripts.
:::

### NATS

NATS JetStream provides the message queue used by the Go services.

- `NATS_HOST`
  The NATS hostname used inside the Compose network. Defaults to `nats`.
- `NATS_PORT`
  The NATS client port published on the Docker host. Defaults to `4222`. RAGFlow containers connect to NATS on port `4222`.
- `NATS_MONITORING_PORT`
  The NATS monitoring port published on the Docker host. Defaults to `8222`.

### ClickHouse

- `CLICKHOUSE_TCP_PORT`
  The ClickHouse native TCP port published on the Docker host. Defaults to `9900`. RAGFlow containers connect to ClickHouse on port `9000`.
- `CLICKHOUSE_HTTP_PORT`
  The ClickHouse HTTP port published on the Docker host. Defaults to `8123`.

### RAGFlow

- `SVR_HTTP_PORT`
  The target Go API port published by Compose. Defaults to `9380`. Normal browser and API traffic should use the public Nginx port unless direct access is required.
- `ADMIN_SVR_HTTP_PORT`
  The target Go Admin port published by Compose. Defaults to `9381`.
- `SVR_WEB_HTTP_PORT`, `SVR_WEB_HTTPS_PORT`
  The public Nginx ports. Defaults to `80` and `443`.
- `RAGFLOW_IMAGE`
  The Go RAGFlow image used by `docker-compose.yml`. Select the official Go image for the required release, or use the locally built `ragflow:go-local` image.
- `RAGFLOW_CONNECTOR_KEY`
  The key that encrypts the credentials of data source connectors in the database. Use 32 random bytes in standard base64, for example the output of `openssl rand -base64 32`. Not set by default, and then credentials are stored as plaintext. When the key is set, the database migration encrypts the credentials that are already stored. If the key is lost, stored credentials cannot be read: enter them again through the connector update API, or delete and re-create the connector.

:::tip NOTE
If you cannot download the RAGFlow Docker image, try the following mirrors.

- `RAGFLOW_IMAGE=swr.cn-north-4.myhuaweicloud.com/infiniflow/ragflow:nightly`
- `RAGFLOW_IMAGE=registry.cn-hangzhou.aliyuncs.com/infiniflow/ragflow:nightly`

:::

### Embedding Service

- `TEI_MODEL`
  The embedding model served by the optional local text-embeddings-inference service. Its memory requirement depends on the model, runtime backend, precision, batch-token limit, and concurrency. The `tei-cpu` profile uses system RAM; the `tei-gpu` profile primarily uses GPU memory and also consumes system RAM. Verify peak usage on the target hardware and reserve additional host memory for RAGFlow and the other enabled services.

- `TEI_PORT`
  The port used to expose the text-embeddings-inference service to the host machine, allowing **external** access to the text-embeddings-inference service running inside the Docker container. Defaults to `6380`.

### Timezone

- `TZ`
  The local time zone. Defaults to `Asia/Shanghai`.

### Hugging Face Mirror Site

- `HF_ENDPOINT`
  The mirror site for huggingface.co. It is disabled by default. You can uncomment this line if you have limited access to the primary Hugging Face domain.

### User Registration

- `ENABLE_REGISTER`
  - `1`: (Default) Enable user registration.
  - `0`: Disable user registration.

## Service Configuration

[service_conf.yaml.template](https://github.com/infiniflow/ragflow/blob/main/docker/service_conf.yaml.template) specifies the system-level configuration used by the Go API, Admin, Ingestor, and Syncer services.

### `api`

- `host`: The API server's IP address inside the Docker container. Defaults to `0.0.0.0`.
- `http_port`: The API server's serving port inside the Docker container. Defaults to `9380`.
- `trusted_proxies`: The proxy IPs or CIDRs whose `X-Forwarded-For` / `X-Real-IP` headers the Go API server trusts when resolving the client address (used by the agent webhook `ip_whitelist` and login audit records). Defaults to loopback (`['127.0.0.0/8', '::1/128']`), i.e. the nginx bundled in the Docker image. An explicit list *replaces* the default rather than extending it, so keep the loopback entries when adding a proxy placed in front of nginx, for example `['127.0.0.0/8', '::1/128', '10.0.0.0/8']`; an empty list trusts no proxy headers at all.

### `mysql`

- `name`: The MySQL database name. Defaults to `rag_flow`.
- `user`: The username for MySQL.
- `password`: The password for MySQL.
- `port`: The MySQL serving port inside the Docker container. Defaults to `3306`.
- `max_connections`: The maximum number of concurrent connections in the MySQL connection pool. Defaults to `900` in the Go deployment configuration.
- `stale_timeout`: The connection stale timeout in seconds. Defaults to `300` in the Go deployment configuration.
- `max_allowed_packet`: The maximum communication packet size in bytes. Defaults to `1073741824` bytes (`1 GiB`).
- `tls`: The TLS mode for the metadata MySQL connection, passed to [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql#tls) as the `tls` DSN parameter: empty for no TLS, `true` to require and verify TLS, `skip-verify`, `preferred`, or `custom` to verify against a CA bundle. Required by managed MySQL offerings that enforce TLS. (The driver fetches the RSA public key itself during plaintext `caching_sha2_password` authentication, so no `allowPublicKeyRetrieval` option is needed.)
- `tls_ca_file`: The path to a PEM CA bundle used when `tls` is `custom`. The server certificate is verified against these CAs in addition to the system roots.

### `minio`

- `user`: The username for MinIO.
- `password`: The password for MinIO.
- `host`: The MinIO serving IP *and* port inside the Docker container. Defaults to `minio:9000`.

### `S3` (Tigris)

To use [Tigris](https://www.tigrisdata.com) as an S3-compatible storage backend, set `general.storage_engine: s3` in `service_conf.yaml`, set `STORAGE_IMPL=AWS_S3` in `.env`, and configure the `s3:` section:

```yaml
general:
  storage_engine: s3

s3:
  access_key: 'tid_YOUR_ACCESS_KEY'
  secret_key: 'tsec_YOUR_SECRET_KEY'
  region_name: 'auto'
  endpoint_url: 'https://t3.storage.dev'
  bucket: 'ragflow'
  prefix_path: 'ragflow'
  signature_version: 'v4'
  addressing_style: 'virtual'
```

- `access_key` / `secret_key`: Create at [console.tigris.dev](https://console.tigris.dev).
- `region_name`: Must be `auto`.
- `endpoint_url`: `https://t3.storage.dev`, or `https://fly.storage.tigris.dev` on Fly.io.
- `addressing_style`: Must be `virtual`.
- `bucket` / `prefix_path`: Optional. Enables single-bucket mode. Before changing the storage layout, create a recovery point by following [Backup and Restore (v1.x)](../upgrade_and_migration/backup_and_restore_v1.md).

`STORAGE_IMPL` must match `general.storage_engine`. Go refuses a mismatch because selecting another backend does not migrate existing object keys. For an existing deployment, copy and verify its stored objects in the target backend before changing `general.storage_engine`.

When using an external storage backend, you can remove the `minio` service from `docker-compose-base.yml`.

For other S3-compatible backends (AWS S3, Alibaba Cloud OSS, Azure Blob, Google Cloud Storage), see the commented examples in [service_conf.yaml.template](https://github.com/infiniflow/ragflow/blob/main/docker/service_conf.yaml.template).

### `kvrocks`

- `host`: The Kvrocks address used by the Go services. Defaults to `kvrocks:6379` in the Compose deployment.
- `db`: The logical database index. Defaults to `1`.
- `username`: Optional Kvrocks ACL username.
- `password`: The password used by the Go services to access Kvrocks.

### Configure model providers

Go to **User settings** **>** **Model providers** to configure provider credentials, add models, and select the default models for the current account. See [Configure Model API Key](../../guides/models/llm_api_key_setup.md) for instructions.
