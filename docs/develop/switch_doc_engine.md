---
sidebar_position: 3
title: Switch Document Engine
sidebar_label: Switch Document Engine
slug: /switch_doc_engine
sidebar_custom_props: {
  categoryIcon: LucideShuffle
}
---
# Switch Document Engine

Switch your doc engine from Elasticsearch to Infinity or OpenSearch.

---

RAGFlow uses Elasticsearch by default for storing full text and vectors. To switch to [Infinity](https://github.com/infiniflow/infinity/), follow these steps:

1. Back up the existing deployment before switching engines. Switching engines creates a new document-index store; reindex the documents after startup.

2. Stop the Go deployment:

   ```bash
   docker compose --env-file docker/.env -f docker/docker-compose.yml down
   ```

:::caution WARNING
Do not add `-v` unless you intentionally want to delete the deployment's data volumes.
:::

3. Set `DOC_ENGINE=infinity` in **docker/.env**.

4. Start the Go deployment:

   ```bash
   docker compose --env-file docker/.env -f docker/docker-compose.yml up -d
   ```

5. Reindex the documents and verify retrieval before retiring the previous document-engine data.

## Switch to OpenSearch

OpenSearch is supported as an alternative to Elasticsearch. RAGFlow requires OpenSearch 2.19 or later (2.19 LTS or 3.x), which supports RAGFlow's `cosinesimil` `knn_vector` templates on the default Faiss engine, unified cosine scoring, and hybrid BM25 + vector retrieval with inline search pipelines. If you are upgrading a cluster from OpenSearch 2.17 or earlier, reindex any legacy NMSLIB vector indices before use.

1. Set `DOC_ENGINE=opensearch` in **docker/.env** and configure the connection:

   ```bash
   OS_HOST=opensearch39        # compose service name of the OpenSearch container
   OS_PORT=1201                # host port; the container listens on 9201
   OS_USER=admin
   OPENSEARCH_PASSWORD=infini_rag_flow_OS_01
   # Optional; set to aws_sigv4 for an IAM-only Amazon OpenSearch domain.
   OS_AUTH_TYPE=basic
   ```

2. The `os` section of **conf/service_conf.yaml** mirrors these settings:

   ```yaml
   os:
     hosts: 'http://opensearch39:9201'
     username: 'admin'
     password: 'infini_rag_flow_OS_01'
     # insecure_skip_verify: true   # HTTPS only, self-signed dev clusters
   ```

   For an `https://` cluster the server certificate is verified against the
   system trust store. Set `insecure_skip_verify: true` only for a development
   cluster with a self-signed certificate.

3. Start the deployment and reindex the documents, as in the Infinity steps above. The index template in **conf/os_mapping.json** declares `knn_vector` fields for the common embedding dimensions (128–10240); an embedding model whose dimension is not listed there cannot be indexed until a matching template is added.

### Use AWS IAM (SigV4) with Amazon OpenSearch Service

If the domain is IAM-only (the internal user database is disabled), set
`auth_type: 'aws_sigv4'` instead of a username and password:

```yaml
os:
  hosts: 'https://vpc-<domain>.<region>.es.amazonaws.com'
  auth_type: 'aws_sigv4'
  # Optional. Leave empty to use the region from the AWS default chain.
  # aws_region: 'us-east-2'
  # Optional. Defaults to 'es' for an Amazon OpenSearch Service domain.
  # aws_service: 'es'
```

`aws_sigv4` requires an `https://` `os.hosts` endpoint. `http://` addresses are
rejected at start-up because signed headers and temporary session tokens must
not be sent in clear text. `insecure_skip_verify: true` is also rejected in this
mode; use `ca_cert_path` for a private CA instead.

Credentials come from the AWS default chain: environment variables, the shared
config/credentials files, EKS IRSA (`AWS_ROLE_ARN` +
`AWS_WEB_IDENTITY_TOKEN_FILE`), ECS task role, or EC2 instance role. In this
mode `username` and `password` are ignored.

Credential refresh uses the upstream `opensearch-go` AWS signer. The startup
credential check is bounded to 10 seconds; after startup, refreshes of expired
credentials are governed by the AWS SDK credential-provider timeouts and do not
inherit the request deadline.

The IAM principal must be allowed by the domain access policy (for example
`es:ESHttp*`) and mapped to an OpenSearch role that can perform what startup
does: `GET /` for the version check, create the `ragflow_*` and
`ragflow_doc_meta_*` index templates, ensure metadata mappings, then index,
search, and delete documents. A fine-grained-access-control master user or a
role with cluster-level template permissions covers this.

OpenSearch Serverless (`aoss`) is not supported by this mode.
