# RAGFlow Helm chart

This chart deploys the Go server and its web UI. By default, it installs
single-node MySQL, MinIO, Elasticsearch, Kvrocks, NATS JetStream, and ClickHouse.
Each bundled service stores data on a persistent volume.

## Install

Use Helm 3.10 or later and a Kubernetes 1.24 or later cluster with Linux nodes.
The bundled services require dynamic provisioning through a default StorageClass
or a `storageClass` set for each service. Allow at least 4 CPU cores, 16 GiB of RAM,
and 55 GiB of provisionable storage for the default stack.

Create a Secret in the release namespace before installation. The following
example uses OpenSSL to generate credentials for a fresh deployment:

```sh
kubectl create namespace ragflow
kubectl -n ragflow create secret generic ragflow-credentials \
  --from-literal=MYSQL_ROOT_PASSWORD="$(openssl rand -hex 24)" \
  --from-literal=MYSQL_PASSWORD="$(openssl rand -hex 24)" \
  --from-literal=MINIO_PASSWORD="$(openssl rand -hex 24)" \
  --from-literal=ELASTIC_PASSWORD="$(openssl rand -hex 24)" \
  --from-literal=REDIS_PASSWORD="$(openssl rand -hex 24)" \
  --from-literal=CLICKHOUSE_PASSWORD="$(openssl rand -hex 24)" \
  --from-literal=DEFAULT_SUPERUSER_PASSWORD="$(openssl rand -hex 24)" \
  --from-literal=RAGFLOW_CONNECTOR_KEY="$(openssl rand -base64 32)"
```

Set `existingSecret` if you use a different name. `MYSQL_ROOT_PASSWORD` is
required only for bundled MySQL. `REDIS_PASSWORD` is the Go image's setting for
the Kvrocks password. Use hex passwords as shown above so both image versions
can interpolate them into their YAML templates. `DEFAULT_SUPERUSER_PASSWORD`
sets the initial password for `admin@ragflow.io`; the server generates an
initial password when the key is omitted. `RAGFLOW_CONNECTOR_KEY` is optional
and encrypts stored data-source connector credentials. Keep the Secret and
connector key across upgrades and restores.

From the repository root, install the default image (v1.1.0):

```sh
helm upgrade --install ragflow ./helm -n ragflow --wait --timeout 15m
```

For **RAGFlow v1.0.0**, use the overrides for that release's image, entrypoint,
and bundled Elasticsearch version:

```sh
helm upgrade --install ragflow ./helm -n ragflow \
  -f helm/values-v1.0.0.yaml --wait --timeout 15m
```

Run the smoke test and forward the web service to your machine:

```sh
helm test ragflow -n ragflow --logs
kubectl -n ragflow port-forward svc/ragflow 8080:80
```

Open [http://localhost:8080](http://localhost:8080). The smoke test checks that
the web page and the Go API's dependency health endpoint respond through the
same Service.

## Ingress

The chart serves RAGFlow at the root of a hostname. Set an Ingress class if
your cluster does not have a default controller. Create the TLS Secret in the
release namespace before referencing it.

```yaml
ingress:
  enabled: true
  className: nginx
  host: ragflow.example.com
  tlsSecret: ragflow-tls
```

## External services

For each service you already operate, set `enabled: false` and set `host` to a
hostname reachable from a pod. The external services must listen on the ports
used by the image's service configuration.

| Values section | Client port | Additional settings |
| --- | --- | --- |
| `mysql` | 3306 | Set `database` and `user`. Create the database and grant its user permissions to migrate the schema. |
| `minio` | 9000 | Set `user` to the access key. Use the MinIO API with HTTP. |
| `elasticsearch` | 9200 | Set `user`. Use Elasticsearch with HTTP and basic authentication. |
| `kvrocks` | 6379 | Configure password authentication using the `REDIS_PASSWORD` Secret key. |
| `nats` | 4222 | Enable JetStream and allow plain NATS connections from RAGFlow. |
| `clickhouse` | 9000 | Set `database` and `user`. Use the native TCP listener. |

For example:

```yaml
mysql:
  enabled: false
  host: mysql.database.svc.cluster.local
  database: rag_flow
  user: ragflow
```

Store the credentials for the external instances in `existingSecret` under
the same keys. Run the backend services on a private network. The bundled NATS
listener uses unauthenticated client connections, as in the default Go image
configuration.

## Existing 0.x deployments

Install this chart as a new release in a separate namespace. To move existing
data, back up the source services and follow the
[version upgrade guide](../docs/administrator/upgrade_and_migration/start_here.md).
For v1.0.0, the supported 0.x migration source is v0.27.2. The chart creates
fresh PVCs and leaves the old release's volumes in place. Follow the upgrade
guide to migrate the data separately.

Uninstall with `helm uninstall ragflow -n ragflow`. The dependency PVCs are
retained by Kubernetes, and the Secret remains available for a reinstall.
