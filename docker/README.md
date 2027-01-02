# Go Docker deployment

This guide documents the Go implementation of RAGFlow. Use `docker/.env`, `docker/docker-compose.yml`, `Dockerfile`, and `docker/entrypoint.sh` for a Go deployment.

The OSS image runs all services in one `bin/ragflow_server` process. It migrates
the database, starts Admin and initializes the superuser, starts API, then runs
Ingestor, Syncer and Chatter in parallel. The entrypoint renders configuration,
starts nginx, and forwards server options unchanged. No service selection flags
are needed. Stop the container to stop all services.

DeepDoc inference runs in-process; the OSS server does not launch a standalone
DeepDoc service. For inbound channel webhooks, publish the configured listener
ports on the RAGFlow container.

<details open>
<summary><b>📗 Table of Contents</b></summary>

- 🐳 [Docker Compose](#-docker-compose)
- 🐬 [Docker environment variables](#-docker-environment-variables)
- 🐋 [Service configuration](#-service-configuration)
- 📋 [Setup Examples](#-setup-examples)
  - [openGauss DataVec document engine](#opengauss-datavec-document-engine)

</details>

## 🐳 Docker Compose

- **docker-compose.yml**
  Starts the Go RAGFlow container together with the selected dependencies. Publishes the public Nginx application ports (`80`/`443`) and keeps administrative access (`8081` for the Admin UI, `9381` for the Admin API/CLI) separated and bound to `127.0.0.1` by default.
- **docker-compose-base.yml**
  Defines the dependency services on the internal `ragflow` Compose network with no host-published ports by default. The default Go profile uses Elasticsearch, MySQL, MinIO, Kvrocks, NATS, and ClickHouse. Other document engines and metadata databases are selected through `.env`.
- **docker-compose-dev.yml**
  Opt-in Compose override that publishes backing service ports to `127.0.0.1` (overridable via `DEV_BIND_ADDR` or `VB_BIND_ADDR`) for local host-run development.

> **Note:** `docker-compose-macos.yml` are not the Go deployment entry points. Use `docker-compose.yml` on a Linux x86-64 host; macOS is temporarily not supported by the Go backend.

### Quick start

Run the Go release deployment from the repository checkout:

By default:
- Backing services (MySQL, Elasticsearch, MinIO, Kvrocks, NATS, and optional engines) stay strictly on the internal `ragflow` Compose network and publish no host ports.
- Application traffic is served through Nginx on `SVR_WEB_HTTP_PORT` (default `80`) and `SVR_WEB_HTTPS_PORT` (default `443`); `/admin` and `/api/v1/admin` are denied (`403`) on those public listeners.
- Administrative access is separated onto dedicated loopback-bound ports: the Admin UI on `http://127.0.0.1:8081/admin` (`ADMIN_WEB_HTTP_PORT`) and the Admin API/CLI on `127.0.0.1:9381` (`ADMIN_SVR_HTTP_PORT`). Use SSH port forwarding or set `ADMIN_BIND_ADDR` to a trusted management interface if remote admin access is needed.
- `ADMIN_DEFAULT_PASSWORD` is unset in `docker/.env`. On first startup (when no superuser exists), RAGFlow generates a random one-time password and writes it with mode `0600` to `docker/ragflow-logs/admin_bootstrap_password.txt`, or you can set a deployment-specific `ADMIN_DEFAULT_PASSWORD` (or `DEFAULT_SUPERUSER_PASSWORD`) before first startup. Existing administrator credentials are preserved on restarts and upgrades.

```bash
# Enter the Docker deployment directory.
cd ragflow/docker
# Check out the Go v1.1.0 release tag.
git checkout v1.1.0
# Start the Go services and their dependencies in the background.
docker compose -f docker-compose.yml up -d
```

If you use the default Elasticsearch document engine on Linux, set `vm.max_map_count` to at least `262144` on the Docker host:

```bash
sudo sysctl -w vm.max_map_count=262144
```

This change is temporary. To preserve it after a reboot, add `vm.max_map_count=262144` to `/etc/sysctl.conf`.

The `v1.1.0-rc1` tag and later release tags use the Go implementation. The server runs migrations and initializes the superuser before starting its services. Open `http://localhost` after the HTTP health check succeeds.

For local image builds, use the [Go image build guide](../docs/develop/build_docker_image.mdx).

Verify the deployment with:

```bash
docker ps
docker logs --tail 100 ragflow-cpu
curl -f http://localhost/api/v1/system/healthz
```

If `SVR_WEB_HTTP_PORT` is not `80`, append the configured port to the URL. In the RAGFlow open-source 1.0 release, DeepDoc layout analysis, OCR, and table recognition use CPU inference.

### Opt-in host access for local development

Backing services stay internal to the `ragflow` Compose network in default deployments. When running `./bin/ragflow_server` directly on the host or debugging backing services locally, layer `docker-compose-dev.yml` onto `docker-compose-base.yml`:

```bash
docker compose --env-file docker/.env \
  -f docker/docker-compose-base.yml \
  -f docker/docker-compose-dev.yml \
  up -d --wait es01 mysql minio nats kvrocks clickhouse
```

`docker-compose-dev.yml` binds all published backing-service ports to `127.0.0.1` by default. Set `DEV_BIND_ADDR` (or `VB_BIND_ADDR` for Vastbase) only when intentional non-loopback host access is required.

## 🐬 Docker environment variables

The [.env](./.env) file is the user-facing environment file for the Go deployment. Compose also loads shared defaults from [.env](./.env) for included dependency definitions. When a dependency setting exists in both files, keep the credentials and published ports consistent.

### Metadata database

- `DB_TYPE`
  The business metadata database type. Defaults to `mysql`. Set it to `oceanbase` when connecting to OceanBase through its MySQL-compatible protocol.
- `COMPOSE_PROFILES`
  The Docker Compose profiles to enable. By default it contains `${DOC_ENGINE},${DEVICE},metadata-${METADATA_DB_PROFILE}`.
- `METADATA_DB_PROFILE`
  Defaults to `mysql`, preserving the in-cluster MySQL service.

### Elasticsearch

- `STACK_VERSION`
  The version of Elasticsearch. Defaults to `8.19.4`
- `ES_PORT`
  The port used to expose the Elasticsearch service to the host machine, allowing **external** access to the service running inside the Docker container.  Defaults to `1200`.
- `ELASTIC_PASSWORD`
  The password for Elasticsearch.

### Kibana

- `KIBANA_PORT`
  The port used to expose the optional Kibana service to the host machine. Defaults to `6601`. Follow the enablement notes in `.env` before adding the `kibana` profile.

### Resource management

- `MEM_LIMIT`
  The maximum memory available to each Compose service that applies this limit. It is a per-container upper limit, not the minimum host memory, the total memory reserved by RAGFlow, or a guarantee that every container consumes this amount. The default is `8073741824` bytes, approximately `7.52 GiB` (`8.07 GB`).

### MySQL

- `MYSQL_PASSWORD`
  The password for MySQL. Required only when `DB_TYPE=mysql` starts the in-cluster MySQL metadata database.
- `MYSQL_PORT`
  The MySQL port published on the Docker host. Defaults to `3306`. RAGFlow containers connect to MySQL on port `3306`.
- `MYSQL_MAX_PACKET`
  The maximum MySQL communication packet size in bytes. Defaults to `1073741824` bytes (`1 GiB`). Keep the MySQL server's `max_allowed_packet` setting compatible when using an external database.

### MinIO

- `MINIO_CONSOLE_PORT`
  The port used to expose the MinIO console interface to the host machine, allowing **external** access to the web-based console running inside the Docker container. Defaults to `9001`
- `MINIO_PORT`
  The port used to expose the MinIO API service to the host machine, allowing **external** access to the MinIO object storage service running inside the Docker container. Defaults to `9000`.
- `MINIO_USER`
  The username for MinIO.
- `MINIO_PASSWORD`
  The password for MinIO.

### Kvrocks

The Go services use Kvrocks as their Redis-compatible cache. NATS JetStream provides the message queue.

- `KVROCKS_HOST`
  The hostname used by the Go services. Keep the default `kvrocks` for the Compose deployment.
- `KVROCKS_PORT`
  The host-published Kvrocks port. Defaults to `6379`.
- `REDIS_PASSWORD`
  The password shared with the Kvrocks service.

### NATS

The Go services use NATS JetStream for ingestion, synchronization, memory, and knowledge-compilation messages.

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

- `SVR_WEB_HTTP_PORT`, `SVR_WEB_HTTPS_PORT`
  The public Nginx application ports (Web UI and `/api/v1`). Defaults to `80` and `443`. Administrative paths (`/admin`, `/api/v1/admin`) return `403` on these listeners.
- `ADMIN_BIND_ADDR`
  Host interface address bound for the Admin UI (`ADMIN_WEB_HTTP_PORT`) and Admin API (`ADMIN_SVR_HTTP_PORT`). Defaults to `127.0.0.1`. Set to a specific trusted management interface IP only when remote administrative access is required.
- `ADMIN_WEB_HTTP_PORT`
  Dedicated Nginx Admin UI port published on `ADMIN_BIND_ADDR`. Defaults to `8081` (`http://127.0.0.1:8081/admin`).
- `ADMIN_SVR_HTTP_PORT`
  Go Admin REST API / CLI port published on `ADMIN_BIND_ADDR`. Defaults to `9381`.
- `ADMIN_DEFAULT_PASSWORD`
  Optional initial password for the first superuser (`admin@ragflow.io`). Unset by default so first startup generates a random password written once to `docker/ragflow-logs/admin_bootstrap_password.txt` (mode `0600`). Changing it later does not reset an existing superuser's password.
- `SVR_HTTP_PORT`
  Optional direct Go API port (not published by default; normal browser and API traffic should use Nginx on `SVR_WEB_HTTP_PORT`/`SVR_WEB_HTTPS_PORT`). Defaults to `9380`.
- `DEV_BIND_ADDR`
  Host bind address used by the opt-in `docker-compose-dev.yml` override for backing service ports. Defaults to `127.0.0.1`.
- `RAGFLOW_IMAGE`
  The Go Docker image used by `docker-compose.yml`. Use an official Go image tag documented in its release notes, or use the locally built `ragflow:go-local` tag. The RAGFlow Docker image does not include embedding models.
- `RAGFLOW_CONNECTOR_KEY`
  The key that encrypts the credentials of data source connectors in the database. Use 32 random bytes in standard base64, for example the output of `openssl rand -base64 32`. Not set by default, and then credentials are stored as plaintext. When the key is set, the database migration encrypts the credentials that are already stored. If the key is lost, stored credentials cannot be read: enter them again through the connector update API, or delete and re-create the connector.

### Local embedding service

The optional `tei-cpu` and `tei-gpu` profiles start a local text-embeddings-inference service. Its memory requirement depends on the model, runtime backend, precision, batch-token limit, and concurrency. The `tei-cpu` profile uses system RAM; the `tei-gpu` profile primarily uses GPU memory and also consumes system RAM. Verify model loading and peak request usage on the target hardware, and leave additional host memory for RAGFlow, the document engine, databases, and operating system.


### DeepDoc (in-process)

DeepDoc layout analysis (DLA), OCR (text detection/recognition), and table structure recognition (TSR) run **in-process** inside the RAGFlow server using ONNX Runtime — there is no separate DeepDoc service to deploy. ONNX Runtime is statically linked into the server binary (resolved at runtime via dlopen(NULL); no `libonnxruntime.so` is required) and the models are loaded at runtime; `DEEPDOC_MODEL_DIR` overrides the default model directory. `Dockerfile` copies the required model assets into `/ragflow/internal/rag/res/deepdoc`.

In the RAGFlow open-source 1.0 release, DeepDoc uses CPU inference.

### Timezone

- `TZ`
  The local time zone. Defaults to `'Asia/Shanghai'`.

### Hugging Face mirror site

- `HF_ENDPOINT`
  The mirror site for huggingface.co. It is disabled by default. You can uncomment this line if you have limited access to the primary Hugging Face domain.

### Embedding batch size

- `TOKENIZER_EMBEDDING_BATCH_SIZE`
  An optional positive integer that overrides the number of text chunks sent in each embedding request. When it is not set, RAGFlow uses the embedding model's batch size, or `16` if the model does not provide one. Larger values can increase memory usage and may exceed the model provider's request limit; increase it gradually and verify parsing on representative documents.

## 🐋 Service configuration

[service_conf.yaml.template](./service_conf.yaml.template) specifies the system-level configuration for the Go API, Admin, Ingestor, and Syncer services. In a dockerized setup, the generated `service_conf.yaml` file is automatically created from this template by expanding `$NAME`, `${NAME}`, and `${NAME:-default}` placeholders. Other template text, including YAML quotes and comments, is copied verbatim.

Service ports in the template are fixed connection ports. The port variables in
`.env`, such as `OCEANBASE_PORT`, `SEEKDB_PORT`, and `VB_PORT`, control published
host ports in Compose. For an external service on a different port, edit its
port in `service_conf.yaml.template` directly.

- `api`
  - `host`: The API server's IP address inside the Docker container. Defaults to `0.0.0.0`.
  - `http_port`: The API server's serving port inside the Docker container. Defaults to `9380`.

- `admin`
  - `host`: The Admin server's IP address inside the Docker container. Defaults to `0.0.0.0`.
  - `http_port`: The Admin server's serving port inside the Docker container. Defaults to `9381`.

- `mysql`
  - `name`: The MySQL database name. Defaults to `rag_flow`.
  - `user`: The username for MySQL.
  - `password`: The password for MySQL.
  - `port`: The MySQL serving port inside the Docker container. Defaults to `3306`.
  - `max_connections`: The maximum number of concurrent connections in the MySQL connection pool. Defaults to `900`.
  - `stale_timeout`: The connection stale timeout in seconds. Defaults to `300`.
  - `max_allowed_packet`: The maximum communication packet size. Defaults to `1073741824` bytes (`1 GiB`).

- `minio`
  - `user`: The username for MinIO.
  - `password`: The password for MinIO.
  - `host`: The MinIO serving IP *and* port inside the Docker container. Defaults to `minio:9000`.

- `oceanbase`
  - `scheme`: The connection scheme. Set to `mysql` to use mysql config, or other values to use config below.
  - `config`:
    - `db_name`: The OceanBase database name.
    - `user`: The username for OceanBase.
    - `password`: The password for OceanBase.
    - `host`: The hostname of the OceanBase service.
    - `port`: The port of OceanBase.

- `oss`
  - `access_key`: The access key ID used to authenticate requests to the OSS service.
  - `secret_key`: The secret access key used to authenticate requests to the OSS service.
  - `endpoint_url`: The URL of the OSS service endpoint.
  - `region`: The OSS region where the bucket is located.
  - `bucket`: The name of the OSS bucket where files will be stored. When you want to store all files in a specified bucket, you need this configuration item.
  - `prefix_path`: Optional. A prefix path to prepend to file names in the OSS bucket, which can help organize files within the bucket.

- `s3`:
  - `access_key`: The access key ID used to authenticate requests to the S3 service.
  - `secret_key`: The secret access key used to authenticate requests to the S3 service.
  - `endpoint_url`: The URL of the S3-compatible service endpoint. This is necessary when using an S3-compatible protocol instead of the default AWS S3 endpoint.
  - `bucket`: The name of the S3 bucket where files will be stored. When you want to store all files in a specified bucket, you need this configuration item.
  - `region`: The AWS region where the S3 bucket is located. This is important for directing requests to the correct data center.
  - `signature_version`: Optional. The version of the signature to use for authenticating requests. Common versions include `v4`.
  - `addressing_style`: Optional. The style of addressing to use for the S3 endpoint. This can be `path` or `virtual`.
  - `prefix_path`: Optional. A prefix path to prepend to file names in the S3 bucket, which can help organize files within the bucket.

## 📋 Setup Examples

### 🔒 HTTPS Setup

#### Prerequisites

- A registered domain name pointing to your server
- Port 80 and 443 open on your server
- Docker and Docker Compose installed

#### Getting and configuring certificates (Let's Encrypt)

If you want your instance to be available under `https`, follow these steps:

1. **Install Certbot and obtain certificates**
   ```bash
   # Ubuntu/Debian
   sudo apt update && sudo apt install certbot

   # CentOS/RHEL
   sudo yum install certbot

   # openSUSE
   sudo zypper install certbot

   # Obtain certificates (replace with your actual domain)
   sudo certbot certonly --standalone -d your-ragflow-domain.com
   ```

2. **Locate your certificates**
   Once generated, your certificates will be located at:
   - Certificate: `/etc/letsencrypt/live/your-ragflow-domain.com/fullchain.pem`
   - Private key: `/etc/letsencrypt/live/your-ragflow-domain.com/privkey.pem`

3. **Update docker-compose.yml**
   Add the certificate volumes to the `ragflow-cpu` service in `docker-compose.yml`:
   ```yaml
   services:
     ragflow-cpu:
       # ...existing configuration...
       volumes:
         # SSL certificates
         - /etc/letsencrypt/live/your-ragflow-domain.com/fullchain.pem:/etc/nginx/ssl/fullchain.pem:ro
         - /etc/letsencrypt/live/your-ragflow-domain.com/privkey.pem:/etc/nginx/ssl/privkey.pem:ro
         # Switch to HTTPS nginx configuration
         - ./nginx/ragflow.https.conf:/etc/nginx/conf.d/ragflow.conf
         # ...other existing volumes...

   ```

4. **Update nginx configuration**
   Edit `nginx/ragflow.https.conf` and replace `my_ragflow_domain.com` with your actual domain name.

5. **Restart the services**
   ```bash
   docker compose -f docker-compose.yml down
   docker compose -f docker-compose.yml up -d
   ```


> ⚠️ **Important：**
> - Ensure your domain's DNS A record points to your server's IP address.
> - Stop any services running on ports 80/443 before obtaining certificates with `--standalone`.

> 💡 **Tip：** For development or testing, you can use self-signed certificates, but browsers will show security warnings.

#### Alternative: Using existing certificates

If you already have SSL certificates from another provider:

1. Place your certificates in a directory accessible to Docker
2. Update the volume paths in `docker-compose.yml` to point to your certificate files
3. Ensure the certificate file contains the full certificate chain
4. Follow steps 4-5 from the Let's Encrypt guide above

### openGauss DataVec document engine

Use a RAGFlow image that includes the openGauss adapter. For an unreleased
checkout, build the Go image and set `RAGFLOW_IMAGE` to its tag in `docker/.env`.
Set `DOC_ENGINE=opengauss` in the same file. For deployment, export
`OPENGAUSS_PASSWORD` from your shell or secret manager before starting Compose.
Move any existing `OPENGAUSS_*` settings out of the shared `docker/.env`, which
Compose passes to other services. RAGFlow and the bundled database load their
connection defaults from `docker/opengauss/compose.env`.

```bash
cd docker
docker compose up -d
```

Compose pulls the official `opengauss/opengauss-server:7.0.0-RC3.B025` image.
Its amd64 build uses AVX-512DQ and AVX-512VL for HNSW vector inserts.
The database container checks both CPU features in its entrypoint and exits if
either is missing. With `restart: unless-stopped`, Compose may restart it.
Check `docker compose logs opengauss` for the failure message.
On an affected amd64 host, use an external DataVec instance or enable arm64
container emulation and export
`OPENGAUSS_PLATFORM=linux/arm64` before the first startup.
This setting applies only to the database container.

On first start the initialization script creates an A-compatible UTF8 database and
grants the RAGFlow login access to its schema. RAGFlow waits for the database
to become healthy. The database listens inside the Compose network and stores
its data in the `opengauss_data` volume. Before first startup, set
`OPENGAUSS_PASSWORD` to a unique password that meets the openGauss password
policy. For example, `openssl rand -hex 12` prefixed with `Og1!` produces
a suitable password. If first-time initialization fails, correct the settings
and recreate only the newly initialized, unused openGauss volume. For an
existing deployment, rotate the database login password and update the
application configuration together.
[Official image and tags](https://hub.docker.com/r/opengauss/opengauss-server/tags)

To use an **external openGauss instance**, keep `DOC_ENGINE=opengauss` and set
`COMPOSE_PROFILES=${DEVICE},metadata-${METADATA_DB_PROFILE}` in `docker/.env`.
Configure the external host, port, database, schema, login and password using
the exported `OPENGAUSS_*` settings. Set `OPENGAUSS_SSL_MODE=verify-full` and configure
trust for the server certificate. The external instance needs the `vector`
type, the `bm25` and `hnsw` access methods, and a writable schema in an
A-compatible UTF8 database. `DB_TYPE` independently selects the application
metadata database in both deployments.

The engine stores chunks and memory messages in the configured schema. It
ranks tokenized text with DataVec BM25 and uses HNSW for cosine search.
Chat SQL supports single-table reports scoped to authorized datasets. Queries
with joins, subqueries or common table expressions fall back to retrieval.
For data indexed by the older Python adapter, re-index into the new schema.
