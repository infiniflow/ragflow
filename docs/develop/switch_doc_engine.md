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

### Configure shards and replicas

By default, `chunk` and `doc_meta` indices use two primary shards, `skill` and `memory` indices use one, and no index has replicas. To change this, set `number_of_shards` (1 or more) and `number_of_replicas` (0 or more) per index type under `os.index_settings` in **conf/service_conf.yaml**, or in **docker/service_conf.yaml.template** for Docker deployments. Every index type and field is optional. An omitted one keeps its default, and nothing is shared between index types. When OpenSearch is the document engine, RAGFlow refuses to start if a value is not an integer, is out of range, or belongs to an unknown key. Other document engines ignore this section.

Single node: a replica cannot be allocated on the same node as its primary, so keep zero replicas. This example only reduces the chunk shard count:

```yaml
os:
  index_settings:
    chunk:
      number_of_shards: 1
      number_of_replicas: 0
```

Multiple zones: one replica per primary keeps an index available when a data node leaves the cluster. To place the copies in different zones, also configure [shard allocation awareness](https://docs.opensearch.org/latest/tuning-your-cluster/creating-a-cluster/#shard-allocation-awareness) in OpenSearch.

```yaml
os:
  index_settings:
    chunk:
      number_of_shards: 2
      number_of_replicas: 1
    doc_meta:
      number_of_shards: 2
      number_of_replicas: 1
    skill:
      number_of_shards: 1
      number_of_replicas: 1
    memory:
      number_of_shards: 1
      number_of_replicas: 1
```

These settings apply only to indices created after RAGFlow restarts. Existing indices are not changed. Update their replica count with the OpenSearch [update settings API](https://docs.opensearch.org/latest/api-reference/index-apis/update-settings/). Changing the primary shard count of an existing index requires a separate migration, such as a reindex.

At startup, each RAGFlow process writes the `ragflow_mapping` and `ragflow_doc_meta_mapping` index templates with its own settings, and the last process to start wins. Indices that OpenSearch creates automatically on first write take their counts from these templates. If several RAGFlow processes share a cluster, give them all the same `os.index_settings`, and restart them all when you change it.

During a rolling restart, a process that has not restarted yet still creates indices with the old settings. A later restart does not change those indices. To avoid this, stop all RAGFlow processes and then start them again. It is not enough to pause dataset creation and uploads, because memory messages and skill indexing also create indices. If you cannot stop all processes at the same time, check the shard and replica counts of every index created during the rollout, for example with `GET _cat/indices?v&h=index,pri,rep,creation.date.string`.

The two templates are written one after the other. If startup fails between them, only the chunk template has the new counts. Fix the error and restart RAGFlow to write both again, then check the counts of any index created in the meantime.
