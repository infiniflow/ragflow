/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

const webAPI = `/v1`;
const restAPIv1 = `/api/v1`;

export { restAPIv1, webAPI };

import merge from 'lodash/merge';
import apiPrivate from '@/ee/utils/api-private';

const apiEndpoints = {
  // user
  login: `${restAPIv1}/auth/login`,
  logout: `${restAPIv1}/auth/logout`,
  register: `${restAPIv1}/users`,
  setting: `${restAPIv1}/users/me`,
  userInfo: `${restAPIv1}/users/me`,
  tenantInfo: `${restAPIv1}/users/me/models`,
  loginChannels: `${restAPIv1}/auth/login/channels`,
  loginChannel: (channel: string) =>
    `${restAPIv1}/auth/login/${encodeURIComponent(channel)}`,

  // team
  addTenantUser: (tenantId: string) => `${restAPIv1}/tenants/${tenantId}/users`,
  listTenantUser: (tenantId: string) =>
    `${restAPIv1}/tenants/${tenantId}/users`,
  deleteTenantUser: (tenantId: string) =>
    `${restAPIv1}/tenants/${tenantId}/users`,
  listTenant: `${restAPIv1}/tenants`,
  agreeTenant: (tenantId: string) => `${restAPIv1}/tenants/${tenantId}`,

  // llm model
  listAllAddedModels: `${restAPIv1}/models`,
  defaultModel: `${restAPIv1}/models/default`,
  // AIMLAPI agent-authorization (OAuth device grant) — obtain a key from the provider dialog
  listProviders: `${restAPIv1}/providers`,
  addProvider: `${restAPIv1}/providers`,
  addProviderInstance: ({ llm_factory }: { llm_factory: string }) =>
    `${restAPIv1}/providers/${llm_factory}/instances`,
  verifyProviderConnection: ({ provider_name }: { provider_name: string }) =>
    `${restAPIv1}/providers/${provider_name}/connection`,
  listProviderModels: ({ provider_name }: { provider_name: string }) =>
    `${restAPIv1}/providers/${provider_name}/models`,
  listProviderInstances: ({ provider_name }: { provider_name: string }) =>
    `${restAPIv1}/providers/${provider_name}/instances`,
  listInstanceModels: ({
    provider_name,
    instance_name,
    provider_id,
    instance_id,
  }: {
    provider_name: string;
    instance_name: string;
    provider_id?: string;
    instance_id?: string;
  }) =>
    `${restAPIv1}/providers/${provider_id || provider_name}/instances/${instance_id || instance_name}/models`,
  showProviderInstance: ({
    provider_name,
    id,
    provider_id,
  }: {
    provider_name: string;
    id: string;
    provider_id?: string;
  }) =>
    `${restAPIv1}/providers/${provider_id || provider_name}/instances/${id}`,
  addInstanceModel: ({
    provider_name,
    instance_name,
    provider_id,
    instance_id,
  }: {
    provider_name: string;
    instance_name: string;
    provider_id?: string;
    instance_id?: string;
  }) =>
    `${restAPIv1}/providers/${provider_id || provider_name}/instances/${instance_id || instance_name}/models`,
  editInstanceModel: ({
    provider_name,
    instance_name,
    provider_id,
    instance_id,
  }: {
    provider_name: string;
    instance_name: string;
    provider_id?: string;
    instance_id?: string;
  }) =>
    `${restAPIv1}/providers/${provider_id || provider_name}/instances/${instance_id || instance_name}/models`,
  deleteProviderInstance: ({
    provider_name,
    provider_id,
  }: {
    provider_name: string;
    provider_id?: string;
  }) => `${restAPIv1}/providers/${provider_id || provider_name}/instances`,
  updateProviderInstance: ({
    provider_name,
    id,
    provider_id,
  }: {
    provider_name: string;
    id: string;
    provider_id?: string;
  }) =>
    `${restAPIv1}/providers/${provider_id || provider_name}/instances/${id}`,
  updateModelStatus: ({
    provider_name,
    instance_name,
    model_name,
    provider_id,
    instance_id,
  }: {
    provider_name: string;
    instance_name: string;
    model_name: string;
    provider_id?: string;
    instance_id?: string;
  }) =>
    `${restAPIv1}/providers/${provider_id || provider_name}/instances/${instance_id || instance_name}/models/${model_name}`,
  patchInstanceModel: ({
    provider_name,
    instance_name,
    model_name,
    provider_id,
    instance_id,
  }: {
    provider_name: string;
    instance_name: string;
    model_name: string;
    provider_id?: string;
    instance_id?: string;
  }) =>
    `${restAPIv1}/providers/${provider_id || provider_name}/instances/${instance_id || instance_name}/models/${model_name}`,
  deleteInstanceModels: ({
    provider_name,
    instance_name,
    provider_id,
    instance_id,
  }: {
    provider_name: string;
    instance_name: string;
    provider_id?: string;
    instance_id?: string;
  }) =>
    `${restAPIv1}/providers/${provider_id || provider_name}/instances/${instance_id || instance_name}/models`,

  // data source
  dataSourceUpdate: (id: string) => `${restAPIv1}/connectors/${id}`,
  dataSourceSet: `${restAPIv1}/connectors`,
  dataSourceList: `${restAPIv1}/connectors`,
  dataSourceDel: (id: string) => `${restAPIv1}/connectors/${id}`,
  dataSourceRebuild: (id: string) => `${restAPIv1}/connectors/${id}/rebuild`,
  dataSourceLogs: (id: string) => `${restAPIv1}/connectors/${id}/logs`,
  dataSourceDetail: (id: string) => `${restAPIv1}/connectors/${id}`,
  dataSourceTest: (id: string) => `${restAPIv1}/connectors/${id}/test`,
  googleWebAuthStart: (type: 'google-drive' | 'gmail') =>
    `${restAPIv1}/connectors/google/oauth/web/start?type=${type}`,
  googleWebAuthResult: (type: 'google-drive' | 'gmail') =>
    `${restAPIv1}/connectors/google/oauth/web/result?type=${type}`,
  boxWebAuthStart: () => `${restAPIv1}/connectors/box/oauth/web/start`,
  boxWebAuthResult: () => `${restAPIv1}/connectors/box/oauth/web/result`,
  somarkSignInStart: () => `${restAPIv1}/somark/oauth/start`,
  somarkSignInResult: () => `${restAPIv1}/somark/oauth/result`,
  somarkAuthStatus: () => `${restAPIv1}/somark/oauth/status`,
  somarkUsage: (providerName: string, instanceName: string) =>
    `${restAPIv1}/providers/${encodeURIComponent(providerName)}/instances/${encodeURIComponent(instanceName)}/balance`,

  // chat channel
  chatChannelSet: `${restAPIv1}/chat-channels`,
  chatChannelList: `${restAPIv1}/chat-channels`,
  chatChannelDetail: (id: string) => `${restAPIv1}/chat-channels/${id}`,
  chatChannelUpdate: (id: string) => `${restAPIv1}/chat-channels/${id}`,
  chatChannelDel: (id: string) => `${restAPIv1}/chat-channels/${id}`,
  chatChannelRuntime: (id: string) =>
    `${restAPIv1}/chat-channels/${id}/runtime`,

  // plugin
  llmTools: `${restAPIv1}/plugin/tools`,

  chatsTranscriptions: `${restAPIv1}/chat/audio/transcription`,

  recentApps: `${restAPIv1}/recent-apps`,

  // knowledge base

  checkEmbedding: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/embedding/check`,
  kbList: `${restAPIv1}/datasets`,
  datasetFilter: `${restAPIv1}/datasets?type=filter`,
  createKb: `${restAPIv1}/datasets`,
  updateKb: (datasetId: string) => `${restAPIv1}/datasets/${datasetId}`,
  rmKb: `${restAPIv1}/datasets`,
  getKbDetail: (datasetId: string) => `${restAPIv1}/datasets/${datasetId}`,
  getKnowledgeGraph: (knowledgeId: string) =>
    `${restAPIv1}/datasets/${knowledgeId}/graph`,
  knowledgeGraph: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/graph`,
  deleteKnowledgeGraph: (knowledgeId: string) =>
    `${restAPIv1}/datasets/${knowledgeId}/graph`,
  getMeta: `${restAPIv1}/datasets/metadata/flattened`,
  getMetaFieldTypes: `${restAPIv1}/datasets/metadata/field-types`,
  getKnowledgeBasicInfo: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ingestions/summary`,
  artifactsList: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/artifacts`,
  artifactsAlteration: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/artifacts/alteration`,
  artifactsTopicList: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/artifacts/topics`,
  getArtifactPage: (datasetId: string, pageType: string, slug: string) =>
    `${restAPIv1}/datasets/${datasetId}/artifacts/${pageType}/${slug}`,
  getArtifactGraph: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/artifacts/graph`,
  artifactsStructure: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/artifacts/structure`,
  clearWiki: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/artifacts`,
  getDatasetSkillTree: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/skills`,
  getDatasetSkillPage: (datasetId: string, skillKwd: string) =>
    `${restAPIv1}/datasets/${datasetId}/skills/${skillKwd
      .split('/')
      .map((s) => encodeURIComponent(s))
      .join('/')}`,
  deleteDatasetSkillTree: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/skills`,
  deleteDatasetSkillPage: (datasetId: string, skillKwd: string) =>
    `${restAPIv1}/datasets/${datasetId}/skills/${skillKwd
      .split('/')
      .map((s) => encodeURIComponent(s))
      .join('/')}`,
  getDatasetNav: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/navigation`,
  getDatasetNavChildren: (datasetId: string, name: string) =>
    `${restAPIv1}/datasets/${datasetId}/navigation/${name
      .split('/')
      .map((s) => encodeURIComponent(s))
      .join('/')}/children`,
  deleteDatasetNav: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/navigation`,
  deleteDatasetNavNode: (datasetId: string, name: string) =>
    `${restAPIv1}/datasets/${datasetId}/navigation/${name
      .split('/')
      .map((s) => encodeURIComponent(s))
      .join('/')}`,
  // data pipeline log
  fetchDataPipelineLog: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ingestions`,
  getPipelineDetail: (datasetId: string, logId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ingestions/${logId}`,
  getIngestionProgress: (datasetId: string, logId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ingestions/${logId}/progress`,
  listIngestionMessages: (datasetId: string, logId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ingestions/${logId}/messages`,
  fetchPipelineDatasetLogs: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ingestions`,
  listPipelines: `${restAPIv1}/pipelines?type=builtin`,
  runIndex: (datasetId: string, indexType: string) =>
    `${restAPIv1}/datasets/${datasetId}/index?type=${indexType.toLowerCase()}`,
  traceIndex: (datasetId: string, indexType: string) =>
    `${restAPIv1}/datasets/${datasetId}/index?type=${indexType.toLowerCase()}`,
  // Go scheduler compile-status contract.
  compilationStatus: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/compilation/status`,
  compilationPresence: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/compilation/presence`,
  unbindPipelineTask: (datasetId: string, indexType: string, wipe?: boolean) =>
    `${restAPIv1}/datasets/${datasetId}/${indexType.toLowerCase()}${wipe === false ? '?wipe=false' : ''}`,
  getMetaData: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/metadata/summary`,
  updateDocumentsMetadata: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/metadatas`,
  kbUpdateMetaData: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/metadata/config`,
  documentUpdateMetaDataConfig: (datasetId: string, documentId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/${documentId}/metadata/config`,

  // tags
  listTag: (knowledgeId: string) => `${restAPIv1}/datasets/${knowledgeId}/tags`,
  listTagByKnowledgeIds: `${restAPIv1}/datasets/tags/aggregation`,
  removeTag: (knowledgeId: string) =>
    `${restAPIv1}/datasets/${knowledgeId}/tags`,
  renameTag: (knowledgeId: string) =>
    `${restAPIv1}/datasets/${knowledgeId}/tags`,

  // chunk
  chunkList: (datasetId: string, documentId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/${documentId}/chunks`,
  chunkDetail: (datasetId: string, documentId: string, chunkId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/${documentId}/chunks/${chunkId}`,
  documentStructureGraph: (datasetId: string, documentId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/${documentId}/structure/graph`,
  documentStructureClaims: (datasetId: string, documentId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/${documentId}/structure/claims`,
  // Ontology ABox browser: one page of the rows a compile produced in a scope.
  // `kind` / `class` / `property` travel as query parameters so "everything" is
  // the absent key rather than an empty path segment.
  ontologyArtifacts: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ontology/artifacts`,
  // The ABox canvas. A separate endpoint from the artifacts page because the
  // cost model differs: here the budget (`limit` / `hop`) is the parameter and
  // the response reports what it left out.
  ontologyGraph: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ontology/graph`,
  retrievalTest: `${restAPIv1}/datasets/search`,

  // document
  getDocumentList: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents`,
  documentChangeStatus: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/batch-update-status`,
  documentDelete: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents`,
  documentRename: (datasetId: string, documentId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/${documentId}`,
  documentIngest: `${restAPIv1}/documents/ingest`,
  stopAllDocuments: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/stop`,
  documentCreate: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents?type=empty`,
  documentChangeParser: (datasetId: string, documentId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/${documentId}`,
  getDatasetDocumentFileDownload: (datasetId: string, documentId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/${documentId}`,
  documentThumbnails: `${restAPIv1}/thumbnails`,
  getDocumentFile: `${restAPIv1}/documents`,
  documentUpload: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents`,
  webCrawl: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents?type=web`,
  documentInfoUpload: `${restAPIv1}/documents/upload`,
  getDatasetFilter: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents?type=filter`,

  // chat
  createChat: `${restAPIv1}/chats`,
  listChats: `${restAPIv1}/chats`,
  getChat: (chatId: string) => `${restAPIv1}/chats/${chatId}`,
  getAgenticRagConfig: (chatId: string) =>
    `${restAPIv1}/chats/${chatId}/agentic-rag`,
  updateChat: (chatId: string) => `${restAPIv1}/chats/${chatId}`,
  patchChat: (chatId: string) => `${restAPIv1}/chats/${chatId}`,
  deleteChat: (chatId: string) => `${restAPIv1}/chats/${chatId}`,
  bulkDeleteChats: `${restAPIv1}/chats`,
  createSession: (chatId: string) => `${restAPIv1}/chats/${chatId}/sessions`,
  listSessions: (chatId: string) => `${restAPIv1}/chats/${chatId}/sessions`,
  getSession: (chatId: string, sessionId: string) =>
    `${restAPIv1}/chats/${chatId}/sessions/${sessionId}`,
  updateSession: (chatId: string, sessionId: string) =>
    `${restAPIv1}/chats/${chatId}/sessions/${sessionId}`,
  removeSessions: (chatId: string) => `${restAPIv1}/chats/${chatId}/sessions`,
  deleteMessage: (chatId: string, sessionId: string, msgId: string) =>
    `${restAPIv1}/chats/${chatId}/sessions/${sessionId}/messages/${msgId}`,
  thumbup: (chatId: string, sessionId: string, msgId: string) =>
    `${restAPIv1}/chats/${chatId}/sessions/${sessionId}/messages/${msgId}/feedback`,
  completionUrl: `${restAPIv1}/chat/completions`,
  chatTurns: (chatId: string, sessionId: string) =>
    `${restAPIv1}/chats/${chatId}/sessions/${sessionId}/turns`,
  chatsTts: `${restAPIv1}/chat/audio/speech`,
  searchCompletion: (searchId: string) =>
    `${restAPIv1}/searches/${searchId}/completions`,
  chatsMindmap: `${restAPIv1}/chat/mindmap`,
  chatsRelatedQuestions: `${restAPIv1}/chat/recommendation`,

  // next chat
  chatbotPrediction: (chatId: string, sessionId: string, turnId: string) =>
    `${restAPIv1}/chatbots/${encodeURIComponent(chatId)}/sessions/${encodeURIComponent(sessionId)}/turns/${encodeURIComponent(turnId)}/prediction`,
  fetchExternalChatInfo: (id: string) => `${restAPIv1}/chatbots/${id}/info`,

  // local folder source (desktop build only; the route is absent elsewhere)
  localFolderSource: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/local-source`,
  scanLocalFolderSource: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/local-source/scan`,
  rebuildLocalFolderSource: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/local-source/rebuild`,
  previewLocalFolderSource: `${restAPIv1}/system/local-source/preview`,

  // file manager
  listFile: `${restAPIv1}/files`,
  uploadFile: `${restAPIv1}/files`,
  removeFile: `${restAPIv1}/files`,
  getAllParentFolder: `${restAPIv1}/files`,
  createFolder: `${restAPIv1}/files`,
  connectFileToKnowledge: `${restAPIv1}/files/link-to-datasets`,
  getFile: `${restAPIv1}/files`,
  moveFile: `${restAPIv1}/files/move`,

  // system
  getSystemVersion: `${restAPIv1}/system/version`,
  getCapabilities: `${restAPIv1}/capabilities`,
  listDocumentDirectories: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/documents/directories`,
  pickFolder: `${restAPIv1}/system/pick-folder`,
  // Desktop build only: the working directory the next start uses.
  getDesktopSettings: `${restAPIv1}/system/desktop-settings`,
  updateDesktopSettings: `${restAPIv1}/system/desktop-settings`,
  browseFolders: `${restAPIv1}/system/browse-folders`,
  getSystemTokenList: `${restAPIv1}/system/keys`,
  createSystemToken: `${restAPIv1}/system/keys`,
  removeSystemToken: `${restAPIv1}/system/keys`,
  getSystemConfig: `${restAPIv1}/system/config`,
  setLangfuseConfig: `${restAPIv1}/langfuse/api-key`,

  // flow
  listAgentTemplate: `${restAPIv1}/agents/templates`,
  listAgents: `${restAPIv1}/agents`,
  listAgentVersions: `${restAPIv1}/agents/versions`,
  listAgentTags: `${restAPIv1}/agents/tags`,
  updateAgentTags: (agentId: string) => `${restAPIv1}/agents/${agentId}/tags`,
  createAgent: `${restAPIv1}/agents`,
  updateAgent: (agentId: string) => `${restAPIv1}/agents/${agentId}`,
  deleteAgent: (agentId: string) => `${restAPIv1}/agents/${agentId}`,
  agentChatCompletion: `${restAPIv1}/agents/chat/completions`,
  resetAgent: (agentId: string) => `${restAPIv1}/agents/${agentId}/reset`,
  testDbConnect: `${restAPIv1}/agents/test-db-connection`,
  getInputElements: `${webAPI}/canvas/input_elements`,
  debug: (agentId: string, componentId: string) =>
    `${restAPIv1}/agents/${agentId}/components/${componentId}/debug`,
  trace: (agentId: string, messageId: string) =>
    `${restAPIv1}/agents/${agentId}/logs/${messageId}`,
  sharedTrace: (sharedId: string, messageId: string) =>
    `${restAPIv1}/agentbots/${sharedId}/logs/${messageId}`,
  cancelCanvas: (taskId: string) => `${restAPIv1}/tasks/${taskId}/cancel`,
  // agent
  inputForm: (agentId: string, componentId: string) =>
    `${restAPIv1}/agents/${agentId}/components/${componentId}/input-form`,
  fetchVersionList: (id: string) => `${restAPIv1}/agents/${id}/versions`,
  fetchVersion: (agentId: string, versionId: string) =>
    `${restAPIv1}/agents/${agentId}/versions/${versionId}`,
  deleteVersion: (agentId: string, versionId: string) =>
    `${restAPIv1}/agents/${agentId}/versions/${versionId}`,
  updateVersion: (agentId: string, versionId: string) =>
    `${restAPIv1}/agents/${agentId}/versions/${versionId}`,
  applyVersion: (agentId: string, versionId: string) =>
    `${restAPIv1}/agents/${agentId}/versions/${versionId}/apply`,
  getAgent: (id: string) => `${restAPIv1}/agents/${id}`,
  uploadAgentFile: (id?: string) => `${restAPIv1}/agents/${id}/upload`,
  createAgentSession: (agentId: string) =>
    `${restAPIv1}/agents/${agentId}/sessions`,
  fetchAgentLogs: (canvasId: string) => `${webAPI}/canvas/${canvasId}/sessions`,
  fetchAgentSessions: (agentId: string) =>
    `${restAPIv1}/agents/${agentId}/sessions`,
  fetchAgentSessionById: (agentId: string, sessionId: string) =>
    `${restAPIv1}/agents/${agentId}/sessions/${sessionId}`,
  fetchExternalAgentInputs: (canvasId: string) =>
    `${restAPIv1}/agentbots/${canvasId}/inputs`,
  prompt: `${restAPIv1}/agents/prompts`,
  getAttachmentFileDownload: (docId: string) =>
    `${restAPIv1}/agents/attachments/${docId}/download`,
  getAttachmentFilePreview: ({
    docId,
    ext,
    mimeType,
    filename,
  }: {
    docId: string;
    ext?: string;
    mimeType?: string;
    filename?: string;
  }) => {
    const params = new URLSearchParams();
    if (ext) params.set('ext', ext);
    if (mimeType) params.set('mime_type', mimeType);
    if (filename) params.set('filename', filename);
    const query = params.toString();
    return `${restAPIv1}/agents/attachments/${docId}/preview${query ? `?${query}` : ''}`;
  },
  downloadFile: `${restAPIv1}/agents/download`,
  testWebhook: (id: string) => `${restAPIv1}/agents/${id}/webhook/test`,
  issueAgentWebhookCredential: (id: string) =>
    `${restAPIv1}/agents/${id}/webhook/credentials`,
  revokeAgentWebhookCredential: (id: string) =>
    `${restAPIv1}/agents/${id}/webhook/credentials`,
  fetchWebhookTrace: (id: string) => `${restAPIv1}/agents/${id}/webhook/logs`,

  // explore

  // compilation templates
  compilationTemplates: `${restAPIv1}/compilation-templates`,
  compilationTemplate: (id: string) =>
    `${restAPIv1}/compilation-templates/${id}`,
  compilationTemplateGroups: `${restAPIv1}/compilation-template-groups`,
  compilationTemplateGroup: (id: string) =>
    `${restAPIv1}/compilation-template-groups/${id}`,
  wikiPresets: `${restAPIv1}/compilation-templates/wiki-presets`,
  // The model lifecycle: which version of a template is in force, and who
  // moved it there. Separate from the template palette above because a save
  // stops affecting the corpus the moment a model has been published.
  ontologyModels: `${restAPIv1}/ontology-models`,
  ontologyModelCheck: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/check`,
  ontologyModelReview: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/review`,
  ontologyModelPublish: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/publish`,
  ontologyModelReject: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/reject`,
  ontologyModelRetire: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/retire`,
  ontologyModelVersions: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/versions`,
  ontologyModelVersionDiff: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/versions/diff`,
  // The draft against the published version, readable without reviewer rights —
  // the drift panel asks it while deciding what to declare.
  ontologyModelChanges: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/changes`,
  // Findings the operator set aside, scoped to one model × dataset: the next
  // compile must not bring them back, and another corpus must not inherit them.
  ontologyDriftDismissals: (id: string, datasetId: string) =>
    `${restAPIv1}/ontology-models/${id}/datasets/${datasetId}/dismissals`,
  ontologyDriftDismissal: (id: string, datasetId: string, className: string) =>
    `${restAPIv1}/ontology-models/${id}/datasets/${datasetId}/dismissals/${encodeURIComponent(
      className,
    )}`,
  ontologyModelDatasets: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/datasets`,
  // The measured half of a model: what the corpus produced against the
  // declaration, stored when a compile finishes. The read never scans, so a
  // workspace tab costs one row lookup; the POST is the explicit refresh.
  ontologyModelInsight: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/insight`,
  // The read-only product of one version: prose, YAML and JSON schema from the
  // same snapshot.
  ontologyModelContract: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/contract`,
  // The rows themselves, streamed as JSON Lines. Separate from the ABox page
  // read because an export has no page window.
  ontologyInstancesExport: (datasetId: string) =>
    `${restAPIv1}/datasets/${datasetId}/ontology/instances.jsonl`,
  // The assertion queue and the verdicts on it share a path: a review is a
  // write to the rows the read just listed, not a separate resource.
  assertionReview: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/assertions/review`,
  // Actions: the compiled actions of a model, their tool bindings, and the
  // audit of every attempt. The contract edit is a PATCH on one action row
  // because it changes that row and nothing else.
  ontologyModelActions: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/actions`,
  ontologyModelAction: (id: string, actionId: string) =>
    `${restAPIv1}/ontology-models/${id}/actions/${actionId}`,
  ontologyModelActionExecute: (id: string, actionName: string) =>
    `${restAPIv1}/ontology-models/${id}/actions/${actionName}/execute`,
  ontologyModelMCPEndpoint: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/mcp-endpoint`,
  ontologyModelMCPEndpointTools: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/mcp-endpoint/tools`,
  ontologyModelActionBindings: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/action-bindings`,
  ontologyModelActionBinding: (id: string, actionName: string) =>
    `${restAPIv1}/ontology-models/${id}/action-bindings/${actionName}`,
  ontologyModelActionBackfill: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/actions/backfill`,
  ontologyModelActionExecutions: (id: string) =>
    `${restAPIv1}/ontology-models/${id}/action-executions`,
  // The contract's own history: the action row keeps only its newest signature,
  // so "who widened the authorization, and from what" lives here.
  ontologyModelActionContractEdits: (id: string, actionName: string) =>
    `${restAPIv1}/ontology-models/${id}/actions/${actionName}/contract-edits`,
  // One confirmed edit from the compile-quality ledger (ontology.md §2.7).
  compilationTemplateOntologyFix: (id: string) =>
    `${restAPIv1}/compilation-templates/${id}/ontology-fix`,
  // The knowledge layer read on its own: the compiled assertions that fit a
  // declared structure, which is what the agent loop's prefetch calls too.
  ontologyRetrieval: `${restAPIv1}/retrieval/ontology`,

  // mcp server
  listMcpServer: `${restAPIv1}/mcp/servers`,
  getMcpServer: (id: string) => `${restAPIv1}/mcp/servers/${id}`,
  createMcpServer: `${restAPIv1}/mcp/servers`,
  updateMcpServer: (id: string) => `${restAPIv1}/mcp/servers/${id}`,
  deleteMcpServer: (id: string) => `${restAPIv1}/mcp/servers/${id}`,
  importMcpServer: `${restAPIv1}/mcp/servers/import`,
  exportMcpServer: (id: string) =>
    `${restAPIv1}/mcp/servers/${id}?mode=download`,
  testMcpServer: (id: string) => `${restAPIv1}/mcp/servers/${id}/test`,

  // next-search
  createSearch: `${restAPIv1}/searches`,
  getSearchList: `${restAPIv1}/searches`,
  deleteSearch: (params: { search_id: string }) =>
    `${restAPIv1}/searches/${params.search_id}`,
  getSearchDetail: (params: { search_id: string }) =>
    `${restAPIv1}/searches/${params.search_id}`,
  getSearchDetailShare: `${restAPIv1}/searchbots/detail`,
  updateSearchSetting: (params: { search_id: string }) =>
    `${restAPIv1}/searches/${params.search_id}`,
  askShare: `${restAPIv1}/searchbots/ask`,
  mindmapShare: `${restAPIv1}/searchbots/mindmap`,
  getRelatedQuestionsShare: `${restAPIv1}/searchbots/related-questions`,
  retrievalTestShare: `${restAPIv1}/searchbots/retrieval`,

  // memory
  createMemory: `${restAPIv1}/memories`,
  getMemoryList: `${restAPIv1}/memories`,
  getMemoryConfig: (id: string) => `${restAPIv1}/memories/${id}/config`,
  deleteMemory: (id: string) => `${restAPIv1}/memories/${id}`,
  getMemoryDetail: (id: string) => `${restAPIv1}/memories/${id}`,
  updateMemorySetting: (id: string) => `${restAPIv1}/memories/${id}`,
  getMemoryConsolidation: (id: string) =>
    `${restAPIv1}/memories/${id}/consolidation`,
  triggerMemoryConsolidation: (data: { memory_id: string }) =>
    `${restAPIv1}/memories/${data.memory_id}/consolidate`,
  resetMemoryConsolidation: (data: { memory_id: string }) =>
    `${restAPIv1}/memories/${data.memory_id}/consolidation/reset`,
  deleteMemoryMessage: (data: { memory_id: string; message_id: string }) =>
    `${restAPIv1}/messages/${data.memory_id}:${data.message_id}`,
  getMessageContent: (data: { memory_id: string; message_id: string }) =>
    `${restAPIv1}/messages/${data.memory_id}:${data.message_id}/content`,
  updateMessageState: (data: { memory_id: string; message_id: string }) =>
    `${restAPIv1}/messages/${data.memory_id}:${data.message_id}`,

  // data pipeline
  listBuiltinPipelines: `${restAPIv1}/pipelines`,
  getBuiltinPipeline: (id: string) => `${restAPIv1}/pipelines/${id}`,

  // admin
  adminLogin: `${restAPIv1}/admin/login`,
  adminLogout: `${restAPIv1}/admin/logout`,
  adminListUsers: `${restAPIv1}/admin/users`,
  adminCreateUser: `${restAPIv1}/admin/users`,
  adminSetSuperuser: (userId: string) =>
    `${restAPIv1}/admin/users/${encodeURIComponent(userId)}/admin`,
  adminGetUserDetails: (username: string) =>
    `${restAPIv1}/admin/users/${username}`,
  adminUpdateUserStatus: (userId: string) =>
    `${restAPIv1}/admin/users/${encodeURIComponent(userId)}/status`,
  adminUpdateUserPassword: (userId: string) =>
    `${restAPIv1}/admin/users/${encodeURIComponent(userId)}/password`,
  adminDeleteUser: (userId: string) =>
    `${restAPIv1}/admin/users/${encodeURIComponent(userId)}`,
  adminListUserDatasets: (username: string) =>
    `${restAPIv1}/admin/users/${username}/datasets`,
  adminListUserAgents: (username: string) =>
    `${restAPIv1}/admin/users/${username}/agents`,

  adminListServices: `${restAPIv1}/admin/services`,
  adminShowServiceDetails: (serviceId: string) =>
    `${restAPIv1}/admin/services/${serviceId}`,

  adminListRoles: `${restAPIv1}/admin/roles`,
  adminListRolesWithPermission: `${restAPIv1}/admin/roles_with_permission`,
  adminGetRolePermissions: (roleName: string) =>
    `${restAPIv1}/admin/roles/${roleName}/permission`,
  adminAssignRolePermissions: (roleName: string) =>
    `${restAPIv1}/admin/roles/${roleName}/permission`,
  adminRevokeRolePermissions: (roleName: string) =>
    `${restAPIv1}/admin/roles/${roleName}/permission`,
  adminCreateRole: `${restAPIv1}/admin/roles`,
  adminDeleteRole: (roleName: string) => `${restAPIv1}/admin/roles/${roleName}`,
  adminUpdateRoleDescription: (roleName: string) =>
    `${restAPIv1}/admin/roles/${roleName}`,

  adminGetUserPermissions: (username: string) =>
    `${restAPIv1}/admin/users/${username}/permissions`,

  adminListResources: `${restAPIv1}/admin/roles/resources`,

  adminGetSystemVersion: `${restAPIv1}/admin/version`,

  // Sandbox settings
  adminListSandboxProviders: `${restAPIv1}/admin/sandbox/providers`,
  adminGetSandboxProviderSchema: (providerId: string) =>
    `${restAPIv1}/admin/sandbox/providers/${providerId}/schema`,
  adminGetSandboxConfig: `${restAPIv1}/admin/sandbox/config`,
  adminSetSandboxConfig: `${restAPIv1}/admin/sandbox/config`,
  adminTestSandboxConnection: `${restAPIv1}/admin/sandbox/test`,

  // Skill spaces
  skillSpaces: `${restAPIv1}/skills/spaces`,
  skillSpace: (spaceId: string) => `${restAPIv1}/skills/spaces/${spaceId}`,
  skillSpaceByFolder: `${restAPIv1}/skills/space/by-folder`,
  skillConfig: `${restAPIv1}/skills/config`,
  skillSearch: `${restAPIv1}/skills/search`,
  skillIndex: `${restAPIv1}/skills/index`,
  skillReindex: `${restAPIv1}/skills/reindex`,
};

// Enterprise customization overlays: the enterprise repository carries real
// implementations under `web/src/ee/utils/`; upstream ships no-op stubs under
// `web/src/ee-stub/utils/` so this import resolves in both trees. Enterprise
// endpoints must live only in the enterprise ee/ file, never here. Keys in
// the overlay override or extend `apiEndpoints`.
export default merge(apiEndpoints, apiPrivate);
