{{- define "ragflow.mysql" -}}
args:
  - --character-set-server=utf8mb4
  - --collation-server=utf8mb4_unicode_ci
  - --max-allowed-packet=1G
env:
  - name: MYSQL_DATABASE
    value: {{ .Values.mysql.database | quote }}
  - name: MYSQL_USER
    value: {{ .Values.mysql.user | quote }}
  {{- include "ragflow.secretEnv" (dict "root" . "name" "MYSQL_ROOT_PASSWORD") | nindent 2 }}
  {{- include "ragflow.secretEnv" (dict "root" . "name" "MYSQL_PASSWORD") | nindent 2 }}
readinessProbe:
  exec:
    command:
      - sh
      - -ec
      - 'MYSQL_PWD="$MYSQL_PASSWORD" mysql --host=127.0.0.1 --user="$MYSQL_USER" "$MYSQL_DATABASE" --execute="SELECT 1"'
  timeoutSeconds: 5
{{- end -}}

{{- define "ragflow.minio" -}}
args: ["server", "--console-address", ":9001", "/data"]
env:
  - name: MINIO_ROOT_USER
    value: {{ .Values.minio.user | quote }}
  {{- include "ragflow.secretEnv" (dict "root" . "name" "MINIO_ROOT_PASSWORD" "key" "MINIO_PASSWORD") | nindent 2 }}
readinessProbe:
  httpGet:
    path: /minio/health/live
    port: client
{{- end -}}

{{- define "ragflow.elasticsearch" -}}
env:
  - name: ES_SETTING_DISCOVERY_TYPE
    value: single-node
  - name: ES_SETTING_XPACK_SECURITY_ENABLED
    value: "true"
  - name: ES_SETTING_XPACK_SECURITY_HTTP_SSL_ENABLED
    value: "false"
  - name: ES_SETTING_XPACK_SECURITY_TRANSPORT_SSL_ENABLED
    value: "false"
  - name: ES_SETTING_NODE_STORE_ALLOW__MMAP
    value: "false"
  - name: ES_JAVA_OPTS
    value: {{ .Values.elasticsearch.javaOpts | quote }}
  {{- include "ragflow.secretEnv" (dict "root" . "name" "ELASTIC_PASSWORD") | nindent 2 }}
readinessProbe:
  exec:
    command:
      - sh
      - -ec
      - 'curl -fsS -u "elastic:$ELASTIC_PASSWORD" "http://127.0.0.1:9200/_cluster/health?wait_for_status=yellow&timeout=3s"'
  timeoutSeconds: 5
{{- end -}}

{{- define "ragflow.kvrocks" -}}
command: ["/bin/sh", "-ec"]
args:
  - |
    : "${REDIS_PASSWORD:?REDIS_PASSWORD must be set}"
    umask 077
    printf 'bind 0.0.0.0\nport 6379\ndir /var/lib/kvrocks\nrequirepass %s\n' "$REDIS_PASSWORD" > /tmp/kvrocks.conf
    exec kvrocks -c /tmp/kvrocks.conf --dir /var/lib/kvrocks
securityContext:
  runAsUser: 0 # Matches the Compose entrypoint's data directory permissions.
env:
  {{- include "ragflow.secretEnv" (dict "root" . "name" "REDIS_PASSWORD") | nindent 2 }}
readinessProbe:
  exec:
    command:
      - sh
      - -ec
      - '[ "$(REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli ping)" = PONG ]'
{{- end -}}

{{- define "ragflow.nats" -}}
args: ["-js", "-sd", "/data", "-m", "8222"]
readinessProbe:
  httpGet:
    path: /healthz?js-enabled-only=true
    port: 8222
{{- end -}}

{{- define "ragflow.clickhouse" -}}
env:
  - name: CLICKHOUSE_USER
    value: {{ .Values.clickhouse.user | quote }}
  - name: CLICKHOUSE_DB
    value: {{ .Values.clickhouse.database | quote }}
  - name: CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT
    value: "1"
  {{- include "ragflow.secretEnv" (dict "root" . "name" "CLICKHOUSE_PASSWORD") | nindent 2 }}
readinessProbe:
  exec:
    command:
      - sh
      - -ec
      - 'clickhouse-client --host 127.0.0.1 --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --database "$CLICKHOUSE_DB" --query "SELECT 1"'
  timeoutSeconds: 5
{{- end -}}
