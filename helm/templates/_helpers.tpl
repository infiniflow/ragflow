{{- define "ragflow.name" -}}
{{- if not (regexMatch "^[a-z][a-z0-9-]*$" .Release.Name) -}}
{{- /* Helm allows dots and leading digits. Hash the original to distinguish normalized names. */ -}}
{{- $label := .Release.Name | replace "." "-" | trunc 46 | trimSuffix "-" -}}
{{- printf "ragflow-%s-%s" $label (.Release.Name | sha256sum | trunc 8) -}}
{{- else if contains "ragflow" .Release.Name -}}
{{- .Release.Name -}}
{{- else -}}
{{- printf "%s-ragflow" .Release.Name -}}
{{- end -}}
{{- end -}}

{{- define "ragflow.componentName" -}}
{{- $name := include "ragflow.name" .root -}}
{{- /* Reserve 11 of 63 label characters for the StatefulSet revision suffix and one for the component separator. */ -}}
{{- $max := int (sub 51 (len .component)) -}}
{{- if gt (len $name) $max -}}
{{- $name = printf "%s-%s" ($name | trunc (int (sub $max 9)) | trimSuffix "-") ($name | sha256sum | trunc 8) -}}
{{- end -}}
{{- printf "%s-%s" $name .component -}}
{{- end -}}

{{- define "ragflow.selectorLabels" -}}
app.kubernetes.io/name: ragflow
app.kubernetes.io/instance: {{ .root.Release.Name | quote }}
app.kubernetes.io/component: {{ .component | quote }}
{{- end -}}

{{- define "ragflow.image" -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}

{{- define "ragflow.dependencies" -}}
mysql: {port: 3306, env: MYSQL_HOST, data: /var/lib/mysql}
minio: {port: 9000, env: MINIO_HOST, data: /data}
elasticsearch: {port: 9200, env: ES_HOST, data: /usr/share/elasticsearch/data}
kvrocks: {port: 6379, env: KVROCKS_HOST, data: /var/lib/kvrocks}
nats: {port: 4222, env: NATS_HOST, data: /data}
clickhouse: {port: 9000, env: CLICKHOUSE_HOST, data: /var/lib/clickhouse}
{{- end -}}

{{- define "ragflow.host" -}}
{{- $settings := index .root.Values .component -}}
{{- if $settings.enabled -}}
{{- include "ragflow.componentName" . -}}
{{- else -}}
{{- required (printf "%s.host is required when %s.enabled is false" .component .component) $settings.host -}}
{{- end -}}
{{- end -}}

{{- define "ragflow.secretEnv" -}}
- name: {{ .name }}
  valueFrom:
    secretKeyRef:
      name: {{ required "existingSecret is required" .root.Values.existingSecret | quote }}
      key: {{ default .name .key }}
      {{- if .optional }}
      optional: true
      {{- end }}
{{- end -}}
