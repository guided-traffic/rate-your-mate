{{/*
Expand the name of the chart.
*/}}
{{- define "rate-your-mate.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "rate-your-mate.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "rate-your-mate.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "rate-your-mate.labels" -}}
helm.sh/chart: {{ include "rate-your-mate.chart" . }}
{{ include "rate-your-mate.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "rate-your-mate.selectorLabels" -}}
app.kubernetes.io/name: {{ include "rate-your-mate.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "rate-your-mate.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "rate-your-mate.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Backend labels
*/}}
{{- define "rate-your-mate.backendLabels" -}}
{{ include "rate-your-mate.labels" . }}
app.kubernetes.io/component: backend
{{- end }}

{{/*
Backend selector labels
*/}}
{{- define "rate-your-mate.backendSelectorLabels" -}}
{{ include "rate-your-mate.selectorLabels" . }}
app.kubernetes.io/component: backend
{{- end }}

{{/*
Frontend labels
*/}}
{{- define "rate-your-mate.frontendLabels" -}}
{{ include "rate-your-mate.labels" . }}
app.kubernetes.io/component: frontend
{{- end }}

{{/*
Frontend selector labels
*/}}
{{- define "rate-your-mate.frontendSelectorLabels" -}}
{{ include "rate-your-mate.selectorLabels" . }}
app.kubernetes.io/component: frontend
{{- end }}

{{/*
Render an env var holding a comma-separated list of IDs. The value is either a
string ("a,b,c", as before) or a YAML list, one ID per item, so that a values
file can carry a comment per entry. List items are joined with ",".

kind "steamId": Steam IDs (17 digits) exceed float64 precision, and Helm reads
every number of a values file as float64: an unquoted ID silently becomes a
different ID. Strings and exact integers (--set) are accepted; anything else
fails the render.
kind "appId": Steam App IDs are small enough for float64; whole numbers are
accepted as numbers or strings.
Usage: include "rate-your-mate.idListEnv" (dict "name" "BANNED_STEAM_IDS" "kind" "steamId" "value" .Values.backend.env.BANNED_STEAM_IDS)
*/}}
{{- define "rate-your-mate.idListEnv" -}}
{{- $items := list }}
{{- if kindIs "slice" .value }}
{{- $items = .value }}
{{- else if .value }}
{{- $items = list .value }}
{{- end }}
{{- $ids := list }}
{{- range $items }}
{{- if kindIs "string" . }}
{{- $ids = append $ids (trim .) }}
{{- else if or (kindIs "int64" .) (kindIs "int" .) }}
{{- $ids = append $ids (toString .) }}
{{- else if and (eq $.kind "appId") (kindIs "float64" .) (eq . (float64 (int64 .))) }}
{{- $ids = append $ids (int64 . | toString) }}
{{- else if eq $.kind "steamId" }}
{{- fail (printf "backend.env.%s: Steam IDs must be quoted strings, e.g. \"76561198000000000\" or a list of them (use --set-string on the command line); got %s %v" $.name (kindOf .) .) }}
{{- else }}
{{- fail (printf "backend.env.%s: entries must be whole numbers or strings; got %s %v" $.name (kindOf .) .) }}
{{- end }}
{{- end }}
{{- $ids = without $ids "" }}
{{- if $ids -}}
- name: {{ .name }}
  value: {{ join "," $ids | quote }}
{{- end }}
{{- end }}

{{/*
Name of the Secret this chart creates for an inline PostgreSQL password.
*/}}
{{- define "rate-your-mate.postgresSecretName" -}}
{{- printf "%s-postgres" (include "rate-your-mate.fullname" .) }}
{{- end }}

{{/*
True (non-empty) when the chart has to create the PostgreSQL password Secret:
type=postgres, an inline password, and no secret key for it.
*/}}
{{- define "rate-your-mate.postgresInlinePassword" -}}
{{- $pg := .Values.database.postgres -}}
{{- if and (eq .Values.database.type "postgres") $pg.password (not (and $pg.existingSecret.name $pg.existingSecret.keys.password)) -}}
true
{{- end -}}
{{- end }}

{{/*
True (non-empty) when the PostgreSQL CA certificate is mounted.
*/}}
{{- define "rate-your-mate.postgresCA" -}}
{{- if and (eq .Values.database.type "postgres") .Values.database.postgres.caSecret.name -}}
true
{{- end -}}
{{- end }}

{{/*
One PostgreSQL env var: from existingSecret when its key is set, otherwise the
inline value.
Usage: include "rate-your-mate.postgresEnv" (dict "name" "POSTGRES_HOST" "key" "host" "value" .host "pg" $pg)
*/}}
{{- define "rate-your-mate.postgresEnv" -}}
- name: {{ .name }}
{{- $key := index .pg.existingSecret.keys .key }}
{{- if and .pg.existingSecret.name $key }}
  valueFrom:
    secretKeyRef:
      name: {{ .pg.existingSecret.name }}
      key: {{ $key }}
{{- else }}
  value: {{ .value | toString | quote }}
{{- end }}
{{- end }}
