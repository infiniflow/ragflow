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

export default {
  translation: {
    common: {
      confirm: 'Confirm',
      back: 'Back',
      noResults: 'No results found',
      selectPlaceholder: 'Select value',
      selectAll: 'Select all',
      delete: 'Delete',
      deleteModalTitle: 'Are you sure to delete it ?',
      deleteThem: 'Are you sure to delete them ?',
      removeIt: 'Are you sure to remove it ?',
      removeThem: 'Are you sure to remove them ?',
      ok: 'Ok',
      cancel: 'Cancel',
      yes: 'Yes',
      no: 'No',
      total: 'Total',
      top: 'Top {{top}}',
      rename: 'Rename',
      renameDescription: 'Enter a new name for this item.',
      name: 'Name',
      save: 'Save',
      stop: 'Stop',
      resume: 'Resume',
      namePlaceholder: 'Please input name',
      nameSlashError: 'Name cannot contain "/"',
      descriptionPlaceholder: 'Enter description',
      descriptionMaxLength: 'Description must be at most {{max}} characters.',
      next: 'Next',
      prev: 'Previous',
      create: 'Create',
      createdAt: 'Created at',
      edit: 'Edit',
      configuration: 'Configuration',
      upload: 'Upload',
      english: 'English',
      portugueseBr: 'Portuguese (Brazil)',
      chinese: 'Simplified Chinese',
      traditionalChinese: 'Traditional Chinese',
      russian: 'Russian',
      indonesian: 'Indonesian',
      indonesia: 'Indonesian',
      spanish: 'Spanish',
      vietnamese: 'Vietnamese',
      japanese: 'Japanese',
      german: 'German',
      french: 'French',
      italian: 'Italian',
      bulgarian: 'Bulgarian',
      arabic: 'Arabic',
      turkish: 'Turkish',
      dutch: 'Dutch',
      slovak: 'Slovak',
      czech: 'Czech',
      language: 'Language',
      languageMessage: 'Please input your language!',
      languagePlaceholder: 'select your language',
      copy: 'Copy',
      copied: 'Copied',
      readOnly: 'Read-only',
      viewMore: 'View more',
      viewLess: 'View less',
      comingSoon: 'Coming soon',
      download: 'Download',
      close: 'Close',
      preview: 'Preview',
      documentPreview: {
        htmlTitle: 'HTML document preview',
        emailHtmlTitle: 'Email HTML preview',
        decodeFailed: 'Failed to decode document content',
        emailParseFallback:
          'Failed to parse this email. Showing the original source instead.',
        from: 'From',
        to: 'To',
        cc: 'CC',
        date: 'Date',
        noSubject: '(No subject)',
        emptyEmailBody: '(No body content)',
        attachments: 'Attachments ({{count}})',
        unnamedAttachment: 'Unnamed attachment',
      },
      move: 'Move',
      warn: 'Warn',
      action: 'Action',
      s: 'S',
      pleaseSelect: 'Please select',
      pleaseInput: 'Please input',
      modelUnavailable:
        'The selected model is unavailable (deleted or no permission), please select another one',
      submit: 'Submit',
      clear: 'Clear',
      embedIntoSite: 'Embed into webpage',
      openInNewTab: 'Open in new tab',
      previousPage: 'Previous',
      nextPage: 'Next',
      previous: 'Previous',
      add: 'Add',
      remove: 'Remove',
      search: 'Search',
      reset: 'Reset',
      noDataFound: 'No data found.',
      searchOrEnterToAdd: 'Search or enter to add',
      noData: 'No data available',
      promptPlaceholder: `Please input or use / to quickly insert variables.`,
      mcp: {
        namePlaceholder: 'My MCP server',
        nameRequired:
          'It must be 1–64 characters long and can only contain letters, numbers, hyphens, and underscores.',
        urlPlaceholder: 'https://api.example.com/v1/mcp',
        tokenPlaceholder: 'e.g. eyJhbGciOiJIUzI1Ni...',
      },
      selected: 'Selected',
      seeAll: 'See all',
      bulkOperate: 'Bulk operate',
      owner: 'Owner',
      running: 'Running...',
    },
    login: {
      loginTitle: 'Sign in to your account',
      signUpTitle: 'Create an account',
      login: 'Sign in',
      signUp: 'Sign up',
      loginDescription: 'We’re so excited to see you again!',
      registerDescription: 'Glad to have you on board!',
      emailLabel: 'Email',
      emailPlaceholder: 'Please input email',
      passwordLabel: 'Password',
      passwordPlaceholder: 'Please input password',
      rememberMe: 'Remember me',
      signInTip: 'Don’t have an account?',
      signUpTip: 'Already have an account?',
      nicknameLabel: 'Nickname',
      nicknamePlaceholder: 'Please input nickname',
      register: 'Create an account',
      continue: 'Continue',
      title: 'A leading RAG engine for LLM context',
      start: "Let's get started",
      description:
        'Sign up for free to explore top RAG technology. Create datasets and AIs to empower your business.',
      review: 'from 500+ reviews',
      seeAll: 'See all',
    },
    header: {
      knowledgeBase: 'Dataset',
      chat: 'Chat',
      register: 'Register',
      signin: 'Sign in',
      home: 'Home',
      setting: 'User settings',
      logout: 'Log out',
      fileManager: 'File',
      skills: 'Skills',
      flow: 'Agent',
      search: 'Search',
      welcome: 'Welcome to',
      dataset: 'Dataset',
      memories: 'Memory',
      discord: 'Discord',
      github: 'GitHub',
      help: 'Help',
      teamInvitation: 'Team invitation',
    },
    home: {
      banner: 'Featured updates',
      slide: 'Slide {{number}}',
      recents: 'Recents',
      noRecents: 'No recent applications',
      templates: 'Templates',
      loading: 'Loading templates...',
      noTemplates: 'No templates available',
    },
    sidebar: {
      context: 'Context',
      application: 'Application',
      studio: 'Studio',
      library: 'Library',
      integrations: 'Integrations',
      team: 'Team',
      mcp: 'MCP',
      theme: 'Theme',
      darkTheme: 'Dark theme',
      lightTheme: 'Light theme',
      systemTheme: 'System theme',
      docs: 'Docs',
      language: 'Language',
      version: 'Version',
      collapseSidebar: 'Collapse sidebar',
      expandSidebar: 'Expand sidebar',
    },
    skills: {
      title: 'Skills',
      selectSpace: 'Select a skill space to get started',
      spacePlaceholder: 'Enter space name',
      createSpace: 'Create skill space',
      createSpaceTitle: 'Create new skill space',
      createSpaceDescription:
        'Create a new space to organize and manage your skills.',
      spaceName: 'Space name',
      spaceNamePlaceholder: 'e.g., my-space',
      spaceNameRequired: 'Please enter space name',
      noSpaces: 'No skill space yet. Create your first one!',
      enterSpace: 'Enter',
      spaceCreated: 'Skill space created successfully',
      spaceUpdated: 'Skill space renamed successfully',
      spaceDeleted: 'Skill space deleted successfully',
      fetchError: 'Failed to fetch skills',
      deleteSpaceTitle: 'Delete skill space',
      deleteSpaceDescription:
        'Are you sure you want to delete this skill space? This action cannot be undone and all skills in this space will be permanently deleted.',
      deleteSpaceName: 'Space name',
      deleteSelectedTitle: 'Delete selected spaces',
      deleteSelectedDescription:
        'Are you sure you want to delete {{count}} selected spaces? This action cannot be undone.',
      renameSpaceTitle: 'Rename skill space',
      renameSpaceDescription: 'Enter a new name for this skill space.',
      uploadSuccess: 'Skill uploaded successfully',
      uploadError: 'Failed to upload skill',
      deleteSuccess: 'Skill deleted successfully',
      deleteError: 'Failed to delete skill',
      skillExists:
        'A skill with this name already exists. Please delete it first or use a different name.',
      uploadSkill: 'Upload skill',
      searchPlaceholder: 'Search skills...',
      noSkills: 'No skills yet. Upload your first skill.',
      noSearchResults: 'No skills matching your search',
      filesCount: '{{count}} files',
      foldersCount: '{{count}} folders',
      pageInfo: 'Page {{current}} of {{total}}',
      totalSkills: '{{total}} skills total',
      space: 'spaces',
      sortAsc: 'Sort ascending',
      sortDesc: 'Sort descending',
      backToSkills: 'Back to skills',
      selectFileToView: 'Select a file to view',
      skillName: 'Skill name',
      skillNamePlaceholder: 'e.g., my-awesome-skill',
      skillNameHelp: 'Only letters, numbers, hyphens and underscores allowed',
      name: 'Name',
      description: 'Description',
      source: 'Source',
      version: 'Version',
      skillVersion: 'Version',
      skillVersionPlaceholder: 'e.g., 1.0.0',
      versionFormatHelp: 'Version must be in semver format (e.g., 1.0.0)',
      versionRequired: 'Version is required',
      versionExists: 'This version already exists',
      selectFilesOrFolder: 'Select files or folder',
      uploadDescription:
        'Upload skill files. You can drag and drop files or select a folder.',
      selectFolder: 'Select folder',
      dragFilesHint: 'or drag files below',
      dragFilesTitle: 'Drag skill folder here',
      dragFilesDescription:
        'Drag and drop a skill folder here, or use the "Select Folder" button below.',
      filesSelected: '{{count}} files selected',
      uploading: 'Uploading...',
      files: 'Files',
      noFiles: 'No files',
      versionHistory: 'Version history',
      selectVersion: 'Select version to preview',
      latest: 'Latest',
      metadata: {
        basic: 'Basic info',
        emoji: 'Emoji',
        skillKey: 'Skill key',
        always: 'Always active',
        primaryEnv: 'Primary Environment Variable',
        requires: 'Requirements',
        requiredBins: 'Required Binaries',
        requiredEnv: 'Required Environment Variables',
        anyBins: 'At Least One Required',
        install: 'Dependencies',
        links: 'Links',
        homepage: 'Homepage',
        repository: 'Repository',
        documentation: 'Documentation',
      },
      validation: {
        missing_skill_md:
          'Invalid skill: SKILL.md not found. Please ensure your skill directory contains a valid SKILL.md file.',
        invalid_frontmatter:
          'Invalid skill: SKILL.md must have valid frontmatter (start and end with ---).',
        missing_name:
          'Invalid skill: SKILL.md frontmatter must include a "name" field.',
        invalid_name_format:
          'Invalid skill: "name" must be lowercase and URL-safe (letters, numbers, hyphens only).',
        invalid_version:
          'Invalid skill: "version" must be valid semver (e.g., 1.0.0).',
        invalid_metadata: 'Invalid skill: metadata contains invalid fields.',
        invalid_file_type: 'Invalid skill: Only text-based files are allowed.',
        invalid_path: 'Invalid skill: File path contains invalid characters.',
        file_too_large:
          'Invalid skill: Individual file size exceeds 5MB limit.',
        total_size_exceeded:
          'Invalid skill: Total bundle size exceeds 50MB limit.',
        no_files: 'No files selected. Please select a skill folder.',
        noValidFiles: 'No valid files found. Please check your selection.',
        junkFilesFound:
          'Temporary files detected (e.g., .DS_Store). Please remove them before uploading.',
        read_failed: 'Invalid skill: Failed to read SKILL.md file.',
        invalid: 'Invalid skill format.',
        valid: 'Valid skill format. Ready to upload.',
        versionExists:
          'This version already exists. Please use a different version number.',
        error: 'Validation failed',
      },
      parsedMetadata: 'Parsed from SKILL.md:',
      addSkill: 'Add Skill',
      upload: 'Upload',
      importFromGit: 'Import from Git',
      gitPlatform: 'Platform',
      repoUrl: 'Repository URL',
      repoUrlHelp: 'Supports repository URL with optional path',
      accessToken: 'Access Token',
      githubTokenHelp:
        'For private repos or higher rate limits (5000 req/hour)',
      giteeTokenHelp: 'For private repos or higher rate limits (2000 req/hour)',
      rateLimitInfo: 'Rate Limit Info',
      githubRateLimit:
        'Public repos: 60 requests/hour per IP. Use token for 5000 req/hour.',
      giteeRateLimit:
        'Public repos: 1000 requests/hour per IP. Use token for 2000 req/hour.',
      import: 'Import',
      importing: 'Importing...',
      configureSearch: 'Configure Search',
    },
    skillSearch: {
      configTitle: 'Skill Search Configuration',
      configDesc: 'Configure how skills are indexed and searched',
      embeddingModel: 'Embedding Model',
      embeddingModelPlaceholder: 'Select an embedding model',
      vectorSimilarityWeight: 'Vector Similarity Weight',
      similarityThreshold: 'Similarity Threshold',
      topK: 'Top K Results',
      indexFields: 'Index Fields',
      indexFieldsDesc: 'Select which fields to include in the search index',
      fieldName: 'Name',
      fieldNameDesc: 'Skill name',
      fieldTags: 'Tags',
      fieldTagsDesc: 'Skill tags',
      fieldDescription: 'Description',
      fieldDescriptionDesc: 'Skill description',
      fieldContent: 'Content',
      fieldContentDesc: 'Skill content (e.g., README)',
      weight: 'Weight',
      pureKeyword: 'Keyword only',
      pureVector: 'Vector Only',
      hybrid: 'Hybrid',
      keyword: 'Keyword',
      vector: 'Vector',
      keywordOnly: 'Keyword Only',
      balanced: 'Balanced',
      vectorOnly: 'Vector Only',
      reindex: 'Reindex All',
      reindexing: 'Reindexing...',
      reindexSuccess: 'Reindex successfully',
      reindexError: 'Failed to reindex skills',
      pleaseSelectEmbeddingModel: 'Please select an embedding model',
      saveSuccess: 'Saved successfully',
      saveError: 'Failed to save',
      semanticSearchPlaceholder: 'Search skills by meaning...',
      switchToSemantic: 'Switch to semantic search',
      switchToLocal: 'Switch to local search',
    },
    memories: {
      llmTooltip:
        'Analyzes conversation content, extracts key information, and generates structured memory summaries.',
      embeddingModelTooltip:
        'Converts text into numerical vectors for meaning similarity search and memory retrieval.',
      decisionModel: 'Decision model',
      decisionModelTooltip:
        'Optional. A decision model — not a chat model. It answers with label probabilities, so it does two jobs: it screens stored rows before they are merged (a restatement, a contradiction or small talk is recognised instead of being written as a new observation), and it reranks what recall returns. Leave empty to merge every row unscreened and to keep the fused recall order.',
      rerankModel: 'Rerank model',
      rerankModelTooltip:
        'Optional fallback. Used to order recall results only when no decision model is configured; a decision model, being the sharper of the two, wins when both are set.',
      embeddingModelError:
        'Memory type is required and "raw" cannot be deleted.',
      memoryTypeTooltip: `Raw: The raw dialogue content between the user and the agent (Required by default).
Memory facts: Facts extracted from the conversation, built into a hindsight-style fact graph.`,
      raw: 'raw',
      memoryFacts: 'Memory Facts',
      memoryPipeline: 'Compilation pipeline',
      memoryPipelineTip:
        'Which built-in pipeline extracts this memory. Memory Facts is the default: it extracts the facts in the conversation and builds the fact graph.',
      editName: 'Edit name',
      memory: 'Memory',
      createMemory: 'Create memory',
      name: 'Name',
      memoryNamePlaceholder: 'memory name',
      memoryType: 'Memory type',
      embeddingModel: 'Embedding model',
      selectModel: 'Select model',
      llm: 'LLM',
      delMemoryWarn: `After deletion, all messages in this memory will be deleted and cannot be retrieved by agents.`,
    },
    memory: {
      taskLogDialog: {
        title: 'Memory',
        startTime: 'Start time',
        status: 'Status',
        details: 'Details',

        success: 'Success',
        running: 'Running',
        failed: 'Failed',
      },

      messages: {
        forget: 'Forget',
        forgetMessageTip: 'Are you sure you want to forget?',
        messageDescription:
          'Memory extract is configured with Prompts and Temperature from Advanced Settings.',
        copied: 'Copied!',
        contentEmbed: 'Content embed',
        content: 'Content',
        delMessageWarn: `After forgetting, this message will not be retrieved by agents.`,
        forgetMessage: 'Forget message',
        sessionId: 'Session ID',
        agent: 'Agent',
        type: 'Type',
        validDate: 'Valid date',
        forgetAt: 'Forget at',
        source: 'Source',
        enable: 'Enable',
        action: 'Action',
        observations: 'Observations',
        observationsDescription:
          'Facts and notes are folded into observations. A restated fact adds evidence; a changed value updates the sentence.',
        noObservations: 'No observations yet.',
        observationSources: '{{count}} source(s)',
        consolidateNow: 'Consolidate now',
        consolidationQueued: 'Consolidation queued.',
        retryFailedRows: 'Retry failed rows',
        consolidationResetQueued: 'Failed rows cleared; consolidation queued.',
        consolidationQueueFailed: 'Failed to queue consolidation.',
        consolidationIdle: 'Up to date',
        consolidationPending: 'Pending',
        consolidationWaiting: 'Waiting for extraction',
        consolidationExhausted: 'Gave up after repeated failures',
        consolidationRunning: 'Running',
        consolidationFailed: 'Failed',
        consolidatedAt: 'Consolidated at',
        neverConsolidated: 'Not consolidated yet',
        consolidationAttempts: 'Attempts',
        consolidationError: 'Last error',
      },
      config: {
        titleDescription:
          'Update your memory configuration here, particularly the LLM and prompts.',
        descriptionPlaceholder: 'Describe your memory',
        memorySizeTooltip: `Accounts for each message's content + its embedding vector (≈ Content + Dimensions × 8 Bytes).
Example: A 1 KB message with 1024-dim embedding uses ~9 KB. The 5 MB default limit holds ~500 such messages.`,
        avatar: 'Avatar',
        description: 'Description',
        memorySize: 'Memory size',
        advancedSettings: 'Advanced settings',
        permission: 'Permission',
        onlyMe: 'Only me',
        team: 'Team',
        storageType: 'Storage type',
        storageTypePlaceholder: 'Please select storage type',
        forgetPolicy: 'Forget policy',
        temperature: 'Temperature',
        systemPrompt: 'System prompt',
        systemPromptPlaceholder: 'Please enter system prompt',
        userPrompt: 'User prompt',
        userPromptPlaceholder: 'Please enter user prompt',
      },
      sideBar: {
        messages: 'Messages',
      },
    },
    knowledgeList: {
      welcome: 'Welcome back',
      description: 'Which datasets will you use today?',
      createKnowledgeBase: 'Create dataset',
      builtInTemplate: 'Built-in template',
      ingestionPipeline: 'Ingestion pipeline',
      name: 'Name',
      namePlaceholder: 'Please input name.',
      doc: 'Docs',
      searchKnowledgePlaceholder: 'Search',
      noMoreData: `That's all. Nothing more.`,
      parserRequired: 'Chunk method is required',
      dataFlowRequired: 'Data flow is required',
      dataSource: 'Data source',
      dataSourceStandard: 'Standard',
      dataSourceStandardHint: 'Upload files after creation',
      dataSourceFolder: 'Local folder',
      dataSourceFolderHint: 'Index in place, no copy (desktop)',
      folderPath: 'Folder',
      folderPathPlaceholder: 'Choose a folder',
      pickFolder: 'Choose…',
      pickFolderUnavailable:
        'The folder dialog is unavailable here; type the absolute path instead.',
      folderBrowserTitle: 'Choose a folder',
      folderBrowserHint:
        'Browse the machine that runs the desktop backend and pick the folder to index in place.',
      folderBrowserRoots: 'Volumes',
      folderBrowserUp: 'Up',
      folderBrowserSelect: 'Select this folder',
      folderBrowserEmpty: 'No subfolders',
      folderBrowserLoading: 'Reading folders…',
      folderBrowserFailed: 'Could not read this folder.',
      attachFolderFailed:
        'The dataset was created but the folder could not be attached; open the dataset and add the source again.',
      folderPathRequired: 'Choose a local folder first',
      localSource: {
        recursive: 'Include subfolders',
        importMode: 'Import mode',
        importReference: 'Index in place',
        importCopy: 'Copy into dataset',
        ignorePatterns: 'Ignore patterns',
        ignorePlaceholder: 'Comma-separated, e.g. node_modules, *.tmp',
        previewTitle: 'Folder preview',
        previewLoading: 'Scanning folder preview…',
        previewSummary: '{{count}} files to index, {{size}} total',
        previewSkipped:
          'Skipped {{count}} (binary {{binary}}, video {{video}}, oversized {{oversized}}, cloud {{cloud}})',
        previewTopDirs: 'Largest directories',
        previewUnavailable: 'Could not preview this folder',
        panelTitle: 'Local folder source',
        scanNow: 'Scan now',
        editSettings: 'Edit rules',
        saveSettings: 'Save rules',
        intervalLabel: 'Fallback scan interval (minutes)',
        unbind: 'Remove folder source',
        unbindConfirmTitle: 'Remove local folder source?',
        unbindConfirmBody:
          'This removes indexed documents from this dataset and unbinds the folder. Files on your disk are not deleted.',
        unreachableTitle: 'Folder is currently unreachable',
        unreachableBody:
          'The drive may be unmounted or the path moved. Indexed data and original files are untouched and sync resumes once remounted.',
        replacedTitle: 'Storage volume changed',
        replacedBody:
          'The volume at this path differs from when the source was created. Confirm it is the right folder (or pick a new path) before rebuilding.',
        rebuildConfirm: 'Confirm & rebuild',
        volumePathLabel: 'Source folder path',
        progressAdded: 'Added {{count}}',
        progressUpdated: 'Updated {{count}}',
        progressSkipped: 'Skipped {{count}}',
        progressFailed: 'Failed {{count}}',
        etaEstimating: 'Estimating…',
        etaStalled: 'No progress for a while; waiting on slow files',
        etaDone: 'Done',
        etaRough: 'About {{time}} (rough estimate)',
        etaGood: 'About {{time}}',
        waitingOn: 'Working on',
        progressError: 'Last sync failed',
        skipLedgerTitle: 'Skip ledger ({{count}})',
        skipReason_binary: 'Binary',
        skipReason_video: 'Video',
        skipReason_oversized: 'Over size limit',
        skipReason_unsupported: 'Unsupported type',
        skipReason_cloud_placeholder: 'iCloud placeholder',
        attachRolledBack:
          'Could not attach the folder; the newly created dataset was removed: {{reason}}',
        rebuildTriggered: 'Rebuild scan started',
        scanTriggered: 'Scan started',
        shrinkPreviewHint:
          'New rules remove {{count}} indexed docs (disk files untouched)',
        removalEstimateUnavailable:
          'Removal estimate unavailable right now; rules were not saved',
        shrinkConfirmBody:
          'This change removes {{removed}} of {{total}} indexed documents from the dataset. Files on disk are not deleted. Continue?',
        shrinkConfirmOk: 'Remove & save',
        shrinkCancel: 'Cancel',
        watcherDegradedTitle: 'Live file watching partially degraded',
        watcherDegradedBody:
          'Some directories could not be watched; periodic fallback scans still keep data converging.',
      },
    },
    knowledgeDetails: {
      infoFields: {
        name: 'Name',
        size: 'Size',
        type: 'Type',
        create_time: 'Created at',
        update_time: 'Updated at',
      },
      sourceRoot: 'All files',
      sourceDirectory: 'Folder',
      continueUpload: 'Continue upload',
      uploadPipelineDeletedTitle: 'Parsing pipeline unavailable',
      uploadPipelineDeletedContent:
        'The pipeline configured for this dataset has been deleted or has no published version, so uploaded files cannot be parsed automatically. Reconfigure a pipeline in the dataset settings, or upload now and configure parsing for each file individually.',
      reselectParser: 'Reselect parse method',
      goAddModel: 'Go add model',
      uploadMissingModelsTitle: 'Some files lack a required model',
      fileModelMissing:
        '{{name}} ({{fileType}}) requires adding the {{model}} model',
      missingModelAsr: 'audio (ASR)',
      missingModelVision: 'vision',
      uploadUnsupportedTypesTitle: 'Some file types cannot be parsed',
      fileTypeUnsupported:
        '{{name}} ({{fileType}}): not supported by the current parser configuration',
      fileTypeUnsupportedAutoSwitch:
        '{{name}} ({{fileType}}): not supported by the current parser configuration; it will automatically switch to the built-in {{parser}} configuration',
      fileTypeUnsupportedManualSwitch:
        '{{name}} ({{fileType}}): not supported by the current parser configuration; switch its parsing method manually after upload',
      fileTypeVideoUnsupported:
        '{{name}} ({{fileType}}): video files cannot be parsed yet',
      videoUnsupportedAfterUploadHint:
        'You can continue uploading, but video files cannot be parsed yet and will not be processed.',
      videoUnsupportedParseHint:
        'Video files cannot be parsed yet. Delete this file or convert it to a supported format.',
      reselectParserAfterUploadHint:
        'Continue uploading, then system will automatically switch these files to a supported built-in parsing configuration.',
      manualSwitchAfterUploadHint:
        'Continue uploading, then switch the parsing method for these files manually.',
      mixedSwitchAfterUploadHint:
        'Continue uploading. Some files will switch to a supported built-in parsing configuration automatically; switch the rest manually after upload.',
      reselectParserToParseHint:
        'Reselect a parse method for the affected files, then parse again.',
      addModelAfterUploadHint:
        'Continue uploading, then add the required model to parse these files.',
      addModelToParseHint: 'Add the required model, then parse again.',
      parseBlockedTitle: 'Cannot parse',
      parseBlockedPartialTitle: 'Some files cannot be parsed',
      parseValidFiles: 'Parse valid files',
      parseValidFilesNote: '{{count}} valid files will be parsed.',
      metadata: {
        fields: 'fields',
        selectFiles: 'Selected {{count}} files',
        fieldNameInvalid:
          'Field name can only contain letters, Chinese characters or underscores.',
        builtIn: 'Built-in',
        generation: 'Generation',
        toMetadataSetting: 'Generation settings',
        toMetadataSettingTip: 'Set auto-metadata in Configuration.',
        descriptionTip:
          'Provide descriptions or examples to guide LLM extract values for this field. If left empty, it will rely on the field name.',
        restrictDefinedValuesTip:
          'Enum Mode: Restricts LLM extraction to match preset values only. Define values below.',
        valueExists:
          'Value already exists. Confirm to merge duplicates and combine all associated files.',
        fieldNameExists:
          'Field name already exists. Confirm to merge duplicates and combine all associated files.',
        valueSingleExists:
          'Value already exists. Confirm to merge duplicates .',
        fieldSingleNameExists:
          'Field name already exists. Confirm to merge duplicates .',
        fieldExists: 'Field already exists.',
        fieldSetting: 'Field settings',
        changesAffectNewParses: 'Changes affect new parses only.',
        // editMetadataForDataset: 'View and edit metadata for ',
        restrictDefinedValues: 'Restrict to defined values',
        metadataGenerationSettings: 'Metadata generation settings',
        // manageMetadataForDataset: 'Manage metadata for this dataset',
        manageMetadata: 'Manage metadata',
        metadata: 'Metadata',
        values: 'Values',
        value: 'Value',
        valueRequired: 'Metadata values cannot be empty',
        action: 'Action',
        field: 'Field',
        type: 'Type',
        description: 'Description',
        fieldName: 'Field name',
        editMetadata: 'Edit metadata',
        addMetadata: 'Add metadata',
        deleteWarn: 'This {{field}} will be removed from all associated files',
        deleteManageFieldAllWarn:
          'This field and all its corresponding values will be deleted from all associated files.',
        deleteManageValueAllWarn:
          'This value will be deleted from all associated files.',
        deleteManageFieldSingleWarn:
          'This field and all its corresponding values will be deleted from this file.',
        deleteManageValueSingleWarn:
          'This value will be deleted from this file.',
        deleteSettingFieldWarn: `This field will be deleted; existing metadata won't be affected.`,
        deleteSettingValueWarn: `This value will be deleted; existing metadata won't be affected.`,
      },
      redoAll: 'Clear existing chunks',
      applyAutoMetadataSettings: 'Apply global auto-metadata settings',
      parseFileTip: 'Are you sure to parse?',
      clearChunksReparseTip: 'Are you sure to clear chunks to re-parse?',
      parserConfigReparseTip:
        'Existing chunks were generated using the previous parser settings. Would you like to clear them and re-parse this document using the saved settings?',
      parseFile: 'Parse file',
      emptyMetadata: 'No metadata',
      metadataField: 'Metadata field',
      systemAttribute: 'System attribute',
      localUpload: 'Local upload',
      fileSize: 'File size',
      fileType: 'File type',
      uploadedBy: 'Uploaded by',
      notGenerated: 'Not generated',
      generatedOn: 'Generated on ',
      subbarFiles: 'Files',
      generateKnowledgeGraph:
        'This will extract entities and relationships from all your documents in this dataset. The process may take a while to complete.',
      generateRaptor:
        'Performs recursive clustering and summarization of document chunks to build a hierarchical tree structure, enabling more context-aware retrieval across lengthy documents.',
      generateArtifact:
        'Compiles artifact pages (entity / concept / topic wiki) from every document configured with a knowledge compilation template. Only newly added chunks are processed on each run.',
      generateToSkills:
        'Builds a hierarchical skill tree from this dataset and stores the generated skill pages for search and reuse.',
      raptor: 'RAPTOR',
      artifact: 'Artifact',
      toSkills: 'To skills',
      processingType: 'Processing type',
      dataPipeline: 'Select or switch the parsing mode',
      dataPipelineTitle: 'Ingestion pipeline',
      operations: 'Operations',
      taskId: 'Task ID',
      duration: 'Duration',
      details: 'Details',
      status: 'Status',
      task: 'Task',
      startDate: 'Start date',
      source: 'Source',
      fileName: 'File name',
      datasetLogs: 'Dataset',
      datasourceLogs: 'Data source',
      fileLogs: 'File',
      overview: 'Logs',
      success: 'Success',
      failed: 'Failed',
      completed: 'Completed',
      datasetLog: 'Dataset log',
      ingestionProgress: {
        status: 'Status',
        parsing: 'Parsing',
        completed: 'Completed',
        failed: 'Failed',
        stopped: 'Stopped',
        totalDuration: 'Total duration',
        chunks: 'Chunks',
        currentStage: 'Current stage',
        progress: 'Progress',
        elapsed: 'Elapsed',
        updatedAt: 'Updated at',
        unavailable:
          'Progress information is temporarily unavailable; see the full log.',
        detailUnavailable: 'Detailed progress is temporarily unavailable',
        viewFullLog: 'View full log',
        loadingEarlierEvents: 'Loading earlier events…',
        units: {
          'page:parse': 'Page parsing',
          'chunk:final': 'Text splitting',
          'chunk:keywords': 'Keyword extraction',
          'chunk:tags': 'Tag extraction',
          'chunk:resume': 'Checkpoint recovery',
          'chunk:remaining': 'Information completion',
          'image:crop': 'Image cropping',
          'chunk:embed': 'Embedding',
          'chunk:claim': 'Claim extraction',
          'batch:generate': 'Batch generation',
          'batch:embed': 'Batch embedding',
          'batch:map': 'Batch mapping',
          'job:plan': 'Job planning',
          'page:refine': 'Page refinement',
          'row:dedup': 'Row deduplication',
        },
      },
      created: 'Created',
      learnMore: 'View built-in parser details',
      builtInParserDetails: 'Built-in parser details',
      general: 'General',
      chunkMethodTab: 'Chunk method',
      testResults: 'Results',
      testSetting: 'Setting',
      retrievalTesting: 'Retrieval',
      retrievalTestingDescription:
        'Run retrieval to check if RAGFlow can recover the intended content for the LLM.',
      Parse: 'Parse',
      dataset: 'Dataset',
      testing: 'Retrieval',
      files: 'files',
      knowledgeGraph: 'Knowledge graph',
      compilation: 'Compilation',
      name: 'Name',
      namePlaceholder: 'Please input name!',
      doc: 'Docs',
      datasetDescription:
        'Please wait for your files to finish parsing before starting an AI-powered chat.',
      addFile: 'Add file',
      searchFiles: 'Search your files',
      localFiles: 'Local files',
      emptyFiles: 'Create empty file',
      webCrawl: 'Web crawl',
      chunkNumber: 'Chunks',
      uploadDate: 'Uploaded at',
      parsingMode: 'Parsing mode',
      enabled: 'Enable',
      disabled: 'Disable',
      enabledStatus: 'Enabled',
      disabledStatus: 'Disabled',
      info: 'Info',
      viewError: 'View error',
      action: 'Action',
      parsingStatus: 'Parsing status',
      parsingStatusTip:
        'Document parsing time varies based on several factors. Enabling features like Knowledge Graph, RAPTOR, Auto Question Extraction, or Auto Keyword Extraction will significantly increase processing time. If the progress bar stalls, please consult these two FAQs: https://ragflow.io/docs/dev/faq#why-does-my-document-parsing-stall-at-under-one-percent.',
      processBeginAt: 'Begin at',
      processDuration: 'Duration',
      progressMsg: 'Progress',
      noTestResultsForRuned:
        'No relevant results found. Try adjusting your query or parameters.',
      noTestResultsForNotRuned:
        'No test has been run yet. Results will appear here.',
      testingDescription:
        'Run retrieval to check if RAGFlow can recover the intended content for the LLM. If you have adjusted the default settings, such as keyword similarity weight or similarity threshold, to achieve the optimal results, be aware that these changes will not be automatically saved. You must apply them to your chat assistant settings or the Retrieval agent component settings.',
      similarityThreshold: 'Similarity threshold',
      similarityThresholdTip:
        'RAGFlow employs either a combination of weighted keyword similarity and weighted vector cosine similarity, or a combination of weighted keyword similarity and weighted reranking score during retrieval when a reranker model is selected. This parameter sets the threshold for similarities between the user query and chunks. Any chunk with a similarity score below this threshold will be excluded from the results. By default, the threshold is set to 20. This means that only chunks with hybrid similarity score of 20 or higher will be retrieved. If the vector similarity weight is set to 0, this threshold does not apply.',
      keywordSimilarityWeight: 'Keyword similarity weight',
      keywordSimilarityWeightTip:
        'This sets the weight of keyword similarity in the combined similarity score. The total of the vector and keyword weights must equal 1.0.',
      testText: 'Test text',
      testTextPlaceholder: 'Input your question here!',
      testIntegerValidation: 'Please enter an integer',
      testingLabel: 'Run',
      similarity: 'Hybrid similarity',
      termSimilarity: 'Term similarity',
      vectorSimilarity: 'Vector similarity',
      hits: 'Hits',
      view: 'View',
      filesSelected: 'Files selected',
      upload: 'Upload',
      run: 'Parse',
      runningStatus0: 'Pending',
      runningStatus1: 'Parsing',
      runningStatus2: 'Cancelled',
      runningStatus3: 'Success',
      runningStatus4: 'Fail',
      runningStatusQueued: 'Queued',
      cancelParsingTasks: 'Cancel parsing tasks',
      filesParsing: '{{count}} files parsing',
      filesPending: '{{count}} files pending',
      cancelParsingConfirmTitle: 'Cancel parsing',
      cancelParsingConfirm:
        'Cancel parsing for the {{count}} files that are currently parsing?',
      cancelPendingConfirm:
        'Remove the {{count}} pending files from the parsing queue?',
      cancelTasksSuccess: 'Canceled {{count}} parsing tasks',
      pageRanges: 'Page ranges',
      pageRangesTip:
        'Range of pages to be parsed; pages outside this range will not be processed.',
      fromPlaceholder: 'from',
      fromMessage: 'Missing start page number',
      toPlaceholder: 'to',
      toMessage: 'Missing end page number (excluded)',
      pageRangeFromInvalid: 'Start page must be an integer greater than 0',
      pageRangeToInvalid:
        'End page must be an integer no less than the start page',
      layoutRecognize: 'PDF parser',
      layoutRecognizeTip:
        'Use a visual model for PDF layout analysis to effectively locate document titles, text blocks, images, and tables. If the naive option is chosen, only the plain text in the PDF will be retrieved. Please note that this option currently works ONLY for PDF documents.',
      addPage: 'Add page',
      greaterThan: 'The current value must be greater than to!',
      greaterThanPrevious:
        'The current value must be greater than the previous to!',
      selectFiles: 'Select files',
      changeSpecificCategory: 'Change specific category',
      uploadTitle: 'Drag and drop your file here to upload',
      uploadDescription:
        'Supports single or batch file upload. For a locally deployed RAGFlow: the total file size limit per upload is 1GB, with a batch upload limit of 32 files. There is no cap on the total number of files per account. For cloud.ragflow.io, the total file size limit per upload is 10MB, with each file not exceeding 10MB and a maximum of 128 files per account.',
      chunk: 'Chunk',
      bulk: 'Bulk',
      cancel: 'Cancel',
      close: 'Close',
      rerankModel: 'Rerank model',
      rerankPlaceholder: 'Select value',
      rerankTip: `Optional. If left empty, RAGFlow will use a combination of weighted keyword similarity and weighted vector cosine similarity; if a rerank model is selected, a weighted reranking score will replace the weighted vector cosine similarity. Please be aware that using a rerank model will significantly increase the system's response time.`,
      topK: 'Top-K',
      topKTip: `Used together with the Rerank model, this setting defines the number of text chunks to be sent to the specified reranking model.`,
      delimiter: `Delimiter for text`,
      delimiterTip:
        'A delimiter string is parsed into a list of delimiters. Backticks (` `) are the delimiter-of-delimiters: any matching pair of backticks wraps the characters inside it into one multi-character delimiter; any character outside backticks is itself a delimiter. Delimiters are matched longest-first. Example: \\n`##`; parses to three delimiters — newline (\\n), double hash (##), semicolon (;) — and your text will be split at any of them. Single-char delimiters (e.g. !?; → !, ?, ;) need no backticks; multi-char ones (e.g. ##, END) must be backtick-wrapped.',
      enableChildrenDelimiter: 'Child chunk are used for retrieval',
      childrenDelimiter: 'Delimiter for text',
      childrenDelimiterTip:
        'A delimiter string is parsed into a list of delimiters. Backticks (` `) are the delimiter-of-delimiters: any matching pair of backticks wraps the characters inside it into one multi-character delimiter; any character outside backticks is itself a delimiter. Delimiters are matched longest-first. Example: \\n`##`; parses to three delimiters — newline (\\n), double hash (##), semicolon (;) — and your text will be split at any of them. Single-char delimiters (e.g. !?; → !, ?, ;) need no backticks; multi-char ones (e.g. ##, END) must be backtick-wrapped.',
      delimiterPreviewLabel: 'Splits at:',
      delimiterPreviewEmpty:
        'No delimiters — text will be chunked by size only.',
      delimiterPreviewCount: '({{count}})',

      autoKeywords: 'Number of keywords to extract',
      autoKeywordsTip: `Automatically extract N keywords for each chunk to increase their ranking for queries containing those keywords. Be aware that extra tokens will be consumed by the indexing model specified in 'Configuration'. You can check or update the added keywords for a chunk from the chunk list. For details, see https://ragflow.io/docs/dataset_configuration#content-enhancement-configuration.`,
      autoQuestions: 'Auto-question number',
      autoQuestionsTip: `Automatically extract N questions for each chunk to increase their ranking for queries containing those questions. You can check or update the added questions for a chunk from the chunk list. This feature will not disrupt the chunking process if an error occurs, except that it may add an empty result to the original chunk. Be aware that extra tokens will be consumed by the indexing model specified in 'Configuration'. For details, see https://ragflow.io/docs/dataset_configuration#content-enhancement-configuration.`,
      autoTags: 'Auto-tags',
      redo: 'Do you want to clear the existing {{chunkNum}} chunks?',
      setMetaData: 'Set metadata',
      pleaseInputJson: 'Please enter JSON',
      documentMetaTips: `<p>The metadata is in JSON format(it's not searchable). It will be added into prompt for LLM if any chunks of this document are included in the prompt.</p>
<p>Examples:</p>
<b>The metadata is:</b><br>
<code>
  {
      "Author": "Alex Dowson",
      "Date": "2024-11-12"
  }
</code><br>
<b>The prompt will be:</b><br>
<p>Document: the_name_of_document</p>
<p>Author: Alex Dowson</p>
<p>Date: 2024-11-12</p>
<p>Relevant fragments as following:</p>
<ul>
<li>  Here is the chunk content....</li>
<li>  Here is the chunk content....</li>
</ul>
`,
      metaData: 'Meta data',
      deleteDocumentConfirmContent:
        'The document is associated with the knowledge graph. After deletion, the related node and relationship information will be deleted, but the graph will not be updated immediately. The update graph action is performed during the process of parsing the new document that carries the knowledge graph extraction task.',
      plainText: 'Naive',
      reRankModelWaring: 'Re-rank model is very time consuming.',
    },
    knowledgeConfiguration: {
      imageStrategy: 'Image strategy',
      imageStandard: 'Standard',
      imageStandardDescription:
        'Use the default image handling for this chunker. Reparse existing documents to apply changes.',
      imageReferences: 'Image references',
      imageReferencesDescription:
        'Show images with their surrounding text in retrieval results and chat citations. Vision model descriptions are searchable as separate child chunks. Reparse existing documents to apply changes.',
      builtInSuffix: 'Built in',
      builtInBadge: 'Built in',
      builtInPipelines: 'Built-in pipelines',
      builtin: 'Built-in',
      parserSelectPlaceholder: 'Select a parser',
      parserOptionUnavailable: 'unavailable',
      parserOptionUnavailableMessage:
        'The selected parser or pipeline version is no longer available. Please select again.',
      randomSeedTip:
        'Seed is the starting point for a pseudo-random algorithm that ensures reproducibility of the same output across different runs.',
      datasetDescription: 'Describe your dataset',
      overlappedPercentTip: 'The overlapped percent between two nearby chunks',
      globalIndexModelTip:
        'Used to generate auto-metadata, auto-keywords, and auto-questions. Model performance affects generation quality.',
      globalIndexModel: 'Indexing model',
      settings: 'Settings',
      autoMetadataTip: `Automatically generate metadata. Applies to new files during parsing. Existing files require re-parsing to update (chunks remain preserved). Be aware that extra tokens will be consumed by the indexing model specified in 'Configuration'.`,
      imageTableContextWindow: 'Image & table context window',
      imageTableContextWindowTip:
        'Captures N tokens of text above and below the image & table to provide richer background context.',
      tableContextWindow: 'Table context window',
      tableContextWindowTip:
        'Captures N tokens of text above and below a table to provide richer background context.',
      imageContextWindow: 'Image context window',
      imageContextWindowTip:
        'Captures N tokens of text above and below an image to provide richer background context.',
      autoMetadata: 'Auto metadata',
      mineruOptions: 'MinerU options',
      mineruParseMethod: 'Parse method',
      mineruParseMethodTip:
        'Method for parsing PDF: auto (automatic detection), txt (text extraction), ocr (optical character recognition)',
      mineruFormulaEnable: 'Formula recognition',
      mineruFormulaEnableTip:
        'For /file_parse, enable formula recognition. Hybrid backends apply this switch to inline formulas only; block formulas remain enabled. V1 does not support disabling this option.',
      mineruTableEnable: 'Table recognition',
      mineruTableEnableTip:
        'For /file_parse, enable table recognition and extraction. V1 does not support disabling this option.',
      paddleocrOptions: 'PaddleOCR Options',
      paddleocrApiUrl: 'PaddleOCR API URL',
      paddleocrApiUrlTip: 'The API endpoint URL for PaddleOCR service',
      paddleocrApiUrlPlaceholder:
        'e.g. https://paddleocr-server.com/layout-parsing',
      paddleocrAccessToken: 'AI Studio Access Token',
      paddleocrAccessTokenTip: 'Access token for PaddleOCR API',
      paddleocrAccessTokenPlaceholder: 'Your AI Studio token',
      paddleocrAlgorithm: 'PaddleOCR Algorithm',
      paddleocrAlgorithmTip: 'Algorithm to use for PaddleOCR parsing',
      paddleocrSelectAlgorithm: 'Select Algorithm',
      paddleocrModelNamePlaceholder: 'e.g. paddleocr-from-env-1',
      overlappedPercent: 'Overlap(%)',
      generationScopeTip:
        'Determines whether RAPTOR is generated for the entire dataset or for a single file.',
      scopeDataset: 'Dataset',
      generationScope: 'Generation scope',
      scopeSingleFile: 'Single file',
      autoParse: 'Auto parse',
      rebuildTip:
        'Re-downloads files from the linked data source and parses them again.',
      baseInfo: 'Basic',
      globalIndex: 'Global index',
      dataSource: 'Data source',
      linkSourceSetTip: 'Manage data source linkage with this dataset',
      linkDataSource: 'Link data source',
      deleteGenerateModalContent: `
        <p>Deleting the generated <strong class='text-text-primary'>{{type}}</strong>  results
        will remove all derived entities and relationships from this dataset.
        Your original files will remain intact.<p>
        <br/>
        Do you want to continue?
      `,
      extractRaptor: 'Extract Raptor',
      extractKnowledgeGraph: 'Extract knowledge graph',
      filterPlaceholder: 'please input filter',
      fileFilterTip: '',
      fileFilter: 'File filter',
      setDefaultTip: '',
      setDefault: 'Set as default',
      editLinkDataPipeline: 'Edit ingestion pipeline',
      linkPipelineSetTip: 'Manage ingestion pipeline linkage with this dataset',
      default: 'Default',
      linkDataPipeline: 'Link ingestion pipeline',
      enableAutoGenerate: 'Enable auto generate',
      teamPlaceholder: 'Please select a team.',
      dataFlowPlaceholder: 'Please select a pipeline.',
      buildItFromScratch: 'Build it from scratch',
      dataFlow: 'Pipeline',
      parsingMode: 'Parsing mode',
      manualSetup: 'Custom ingestion pipeline',
      builtIn: 'Built-in parsing template',
      applyParserSettingsTitle: 'Apply parser settings to existing files?',
      parserSettingsChangeWarning:
        'Updated parser settings apply only to newly uploaded files by default. Choose “Yes” to also apply them to all existing files in this dataset, replacing any file-specific parser settings. You’ll need to manually re-parse those files for the changes to affect their content. Choose “No” to keep existing files’ settings unchanged.',
      parserSettingsApplied:
        'Parser settings applied. Re-parse files manually to update their content.',
      parserSettingsApplyFailed:
        'Dataset settings saved, but existing files were not updated. Choose “Yes” to retry.',
      noConfigChunkerHint:
        'The built-in {{name}} parser handles chunking automatically, so no additional configuration is required.',
      name: 'Dataset name',
      photo: 'Dataset photo',
      photoTip: 'You can upload an image up to 4 MB.',
      description: 'Description',
      language: 'Document language',
      languageMessage: 'Please input your language!',
      languagePlaceholder: 'Please input your language!',
      permissions: 'Permissions',
      embeddingModel: 'Embedding model',
      chunkTokenNumber: 'Recommended chunk size',
      chunkTokenNumberMessage: 'Chunk token number for text is required',
      embeddingModelTip:
        'The default embedding model used by the dataset. Once the dataset has chunks, when switching the embedding model, the system randomly samples a few chunks for a compatibility check, re-embeds them with the new embedding model, and computes cosine similarity between the new and old vectors. Switching is allowed only when the average similarity of the sample is ≥ 0.9. Otherwise, you must delete all chunks in the dataset before you can change it.',
      permissionsTip:
        "If it is set to 'Team', all your team members will be able to manage the dataset.",
      chunkTokenNumberTip:
        'It kind of sets the token threshold for a creating a chunk. A segment with fewer tokens than this threshold will be combined with the following segments until the token count exceeds the threshold, at which point a chunk is created. No new chunk is created unless a delimiter is encountered, even if the threshold is exceeded.',
      upload: 'Upload',
      english: 'English',
      chinese: 'Chinese',
      portugueseBr: 'Portuguese (Brazil)',
      embeddingModelPlaceholder: 'Please select a embedding model.',
      checkingEmbedding: 'Checking embedding model compatibility…',
      chunkMethodPlaceholder: 'Please select a chunking method.',
      tableColumnMode: 'Column mode',
      tableColumnModeAuto: 'Auto',
      tableColumnModeManual: 'Manual',
      tableColumnModeAutoDescription:
        'All columns are included in chunk text and stored as metadata (RAGFlow default).',
      tableColumnRoles: 'Column roles',
      tableColumnRolesTip:
        'Choose which columns to include in chunk text (indexed for vector and full-text search), in metadata only (filterable), or both. Changes apply to new parses; re-parse existing documents for roles to take effect.',
      tableColumnRoleIndexing: 'Indexing',
      tableColumnRoleMetadata: 'Metadata',
      tableColumnRoleBoth: 'Both',
      tableColumnRolesEmpty:
        'Upload and parse a CSV or Excel file to begin configuring column roles.',
      tableColumnRolesReparseTip:
        'Re-parse existing documents for the new column roles to take effect.',
      parserLabel: {
        naive: 'General',
        general: 'General',
        qa: 'Q&A',
        resume: 'Resume',
        manual: 'Manual',
        table: 'Table',
        paper: 'Paper',
        book: 'Book',
        laws: 'Laws',
        presentation: 'Presentation',
        picture: 'Picture',
        one: 'One',
        audio: 'Audio',
        email: 'Email',
        tag: 'Tag',
      },
      save: 'Save',
      me: 'Only me',
      team: 'Team',
      cancel: 'Cancel',
      methodTitle: 'Chunking method description',
      methodExamples: 'Examples',
      methodExamplesDescription:
        'The following screenshots are provided for clarification.',
      dialogueExamplesTitle: 'view',
      methodEmpty:
        'This will display a visual explanation of the dataset categories',
      imageLoadFailed: 'Failed to load image',
      audio: `<p>Supported file formats are <b>WAV, MP3, AAC, FLAC, OGG</b> and other common audio formats.</p>
<p>This method transcribes audio files into text using a speech-to-text model.</p>`,
      email: `<p>Supported file formats are <b>EML</b> and <b>MSG</b>.</p>
<p>This method parses email files, extracting header fields (such as From, To, CC, Subject, and Date), the body content, and attachments.</p>`,
      knowledgeCompiler: `<p>This pipeline parses and chunks files, then compiles the chunks into structured knowledge units (knowledge graph, wiki, RAPTOR, mind map, or dataset navigation) via the Knowledge Compiler component.</p>
<p>The compiled knowledge units are emitted as chunks merged into the chunk stream, making it ideal for building a retrievable knowledge layer on top of chunked documents.</p>`,
      book: `<p>Supported file formats are <b>DOCX</b>, <b>PDF</b>, <b>TXT</b>.</p><p>
      For each book in PDF, please set the <i>page ranges</i> to remove unwanted information and reduce analysis time.</p>`,
      laws: `<p>Supported file formats are <b>DOCX</b>, <b>PDF</b>, <b>TXT</b>.</p><p>
      Legal documents typically follow a rigorous writing format. We use text feature to identify split point.
      </p><p>
      The chunk has a granularity consistent with 'ARTICLE', ensuring all upper level text is included in the chunk.
      </p>`,
      manual: `<p>Only <b>PDF</b> is supported.</p><p>
      We assume that the manual has a hierarchical section structure, using the lowest section titles as basic unit for chunking documents. Therefore, figures and tables in the same section will not be separated, which may result in larger chunk sizes.
      </p>`,
      naive: `<p>Supported file formats are <b>MD, MDX, DOCX, XLSX, XLS (Excel 97-2003), PPTX, PDF, TXT, JPEG, JPG, PNG, TIF, GIF, CSV, JSON, EML, HTML</b>.</p>
      <p>This method chunks files using a 'naive' method: </p>
      <p>
      <ul>
      <li>Use vision detection model to split the texts into smaller segments.</li>
      <li>Then, combine adjacent segments until the token count exceeds the threshold specified by 'Chunk token number for text', at which point a chunk is created.</li></ul></p>`,
      paper: `<p>Only <b>PDF</b> file is supported.</p><p>
      Papers will be split by section, such as <i>abstract, 1.1, 1.2</i>. </p><p>
      This approach enables the LLM to summarize the paper more effectively and to provide more comprehensive, understandable responses.
      However, it also increases the context for AI conversations and adds to the computational cost for the LLM. So during a conversation, consider reducing the value of ‘<b>topN</b>’.</p>`,
      presentation: `<p>Supported file formats are <b>PDF</b>, <b>PPTX</b>.</p><p>
      Every page in the slides is treated as a chunk, with its thumbnail image stored.</p><p>
      <i>This chunking method is automatically applied to all uploaded PPT files, so you do not need to specify it manually.</i></p>`,
      qa: `
      <p>
      This chunking method supports <b>XLSX</b> and <b>CSV/TXT</b> file formats.
    </p>
    <ul>
    <li>
      If a file is in <b>XLSX</b> or <b>XLS (Excel 97-2003)</b> format, it should contain two columns without headers: one for questions and the other for answers, with the question column preceding the answer column. Multiple sheets are
      acceptable, provided the columns are properly structured.
    </li>
    <li>
      If a file is in <b>CSV/TXT</b> format, it must be UTF-8 encoded with TAB as the delimiter to separate questions and answers.
    </li>
    </ul>
    <p>
      <i>
        Lines of texts that fail to follow the above rules will be ignored, and
        each Q&A pair will be considered a distinct chunk.
      </i>
    </p>
      `,
      resume: `<p>Supported file formats are <b>DOCX</b>, <b>PDF</b>, <b>TXT</b>.
      </p><p>
      Résumés of various forms are parsed and organized into structured data to facilitate candidate search for recruiters.
      </p>
      `,
      table: `<p>Supported file formats are <b>XLSX</b> and <b>CSV/TXT</b>.</p><p>
      Here are some prerequisites and tips:
      <ul>
    <li>For CSV or TXT file, the delimiter between columns must be <em><b>TAB</b></em>.</li>
    <li>The first row must be column headers.</li>
    <li>Column headers must be meaningful terms to aid your LLM's understanding.
    It is good practice to juxtapose synonyms separated by a slash <i>'/'</i> and to enumerate values using brackets, for example: <i>'Gender/Sex (male, female)'</i>.<p>
    Here are some examples of headers:<ol>
        <li>supplier/vendor<b>'TAB'</b>Color (Yellow, Blue, Brown)<b>'TAB'</b>Sex/Gender (male, female)<b>'TAB'</b>size (M, L, XL, XXL)</li>
        </ol>
        </p>
    </li>
    <li>Every row in table will be treated as a chunk.</li>
    </ul>`,
      picture: `
    <p>Image files are supported, with video support coming soon.</p><p>
    This method employs an OCR model to extract texts from images.
    </p><p>
    If the text extracted by the OCR model is deemed insufficient, a specified visual LLM will be used to provide a description of the image.
    </p>`,
      one: `
    <p>Supported file formats are <b>DOCX, XLSX, XLS (Excel 97-2003), PDF, TXT</b>.
    </p><p>
    This method treats each document in its entirety as a chunk.
    </p><p>
    Applicable when you require the LLM to summarize the entire document, provided it can handle that amount of context length.
    </p>`,
      tag: `<p>A dataset using the 'Tag' chunking method functions as a tag set. Other datasets use it to tag their chunks, and queries to these datasets are also tagged using this tag set.</p>
<p>A tag set will <b>NOT</b> be directly involved in a Retrieval-Augmented Generation (RAG) process.</p>
<p>Each chunk in this dataset is an independent description-tag pair.</p>
<p>Supported file formats include <b>XLSX</b> and <b>CSV/TXT</b>:</p>
<p>If a file is in <b>XLSX</b> format, it should contain two columns without headers: one for tag descriptions and the other for tag names, with the Description column preceding the Tag column. Multiple sheets are acceptable, provided the columns are properly structured.</p>
<p>If a file is in <b>CSV/TXT</b> format, it must be UTF-8 encoded with TAB as the delimiter to separate descriptions and tags.</p>
<p>In a Tag column, <b>comma</b> is used to separate tags.</p>
<i>Lines of texts that fail to follow the above rules will be ignored.</i>
`,
      useRaptor: 'RAPTOR',
      useRaptorTip:
        'RAPTOR can be used for multi-hop question-answering tasks. Navigate to the Files page, click Generate > RAPTOR to enable it. See https://ragflow.io/docs/knowledge_compilation/built_in_templates_and_dedicated_configuration#tree for details.',
      prompt: 'Prompt',
      promptTip:
        'Use the system prompt to describe the task for the LLM, specify how it should respond, and outline other miscellaneous requirements. The system prompt is often used in conjunction with keys (variables), which serve as various data inputs for the LLM. Use a forward slash `/` or the (x) button to show the keys to use.',
      promptMessage: 'Prompt is required',
      promptText: `Summarize the paragraphs below without inventing facts or changing numbers.
Output exactly two parts in the same language as the source:
1. First line: a concise title only.
2. Following lines: a concise summary of the content.
Do not output labels, Markdown headings, bullet points, or any other commentary.

Paragraphs:
{cluster_content}`,
      maxToken: 'Max token',
      maxTokenTip: 'The maximum number of tokens per generated summary chunk.',
      maxTokenMessage: 'Max token is required',
      threshold: 'Threshold',
      thresholdTip:
        'In RAPTOR, chunks are clustered by their semantic similarity. The Threshold parameter sets the minimum similarity required for chunks to be grouped together. A higher Threshold means fewer chunks in each cluster, while a lower one means more.',
      thresholdMessage: 'Threshold is required',
      clusteringMethod: 'Clustering method',
      clusteringMethodTip:
        'Select the RAPTOR clustering method. AHC can use a larger max cluster value, but may require more memory on large inputs.',
      clusteringMethodGmm: 'GMM',
      clusteringMethodAhc: 'AHC',
      maxCluster: 'Max cluster',
      maxClusterTip: 'The maximum number of clusters to create.',
      maxClusterMessage: 'Max cluster is required',
      randomSeed: 'Random seed',
      randomSeedMessage: 'Random seed is required',
      entityTypes: 'Entity types',
      compilationTemplate: 'Operator',
      templateGroups: 'Template groups',
      builtinCompilers: 'Builtin compilers',
      compilationTemplateRequired: 'Please select an operator',
      compilationTemplateUnavailable:
        'The selected operator is unavailable (deleted or no permission), please select another one',
      createTemplate: 'Create template',
      scopeFile: 'File',
      vietnamese: 'Vietnamese',
      pageRank: 'Page rank',
      pageRankTip: `You can assign a higher PageRank score to specific datasets during retrieval. The corresponding score is added to the hybrid similarity scores of retrieved chunks from these datasets, increasing their ranking. See https://ragflow.io/docs/dataset_configuration#basic-information for details.`,
      tagName: 'Tag',
      tagMessage: 'Please select a tag',
      frequency: 'Frequency',
      frequencyPositiveMessage: 'Frequency must be greater than 0',
      frequencyMaxMessage: 'Frequency must be at most {{max}}',
      searchTags: 'Search tags',
      tagCloud: 'Cloud',
      tagTable: 'Table',
      tagSet: 'Tag sets',
      tagSetTip: `
     <p> Select one or multiple tag datasets to auto-tag chunks in your dataset. See https://ragflow.io/docs/dataset_configuration#basic-information for details.</p>
<p>The user query will also be auto-tagged.</p>
This auto-tagging feature enhances retrieval by adding another layer of domain-specific knowledge to the existing dataset.
<p>Difference between auto-tag and auto-keyword:</p>
<ul>
  <li>A tag dataset is a user-defined close-set, whereas keywords extracted by the LLM can be regarded as an open set.</li>
  <li>You must upload tag sets in specified formats before running the auto-tag feature.</li>
  <li>The auto-keyword feature is dependent on the LLM and consumes a significant number of tokens.</li>
</ul>
      `,
      topnTags: 'Top-N tags',
      tags: 'Tags',
      addTag: 'Add tag',
      useGraphRag: 'Knowledge graph',
      useGraphRagTip:
        'Construct a knowledge graph over file chunks of the current dataset to enhance multi-hop question-answering involving nested logic. See https://ragflow.io/docs/knowledge_compilation/built_in_templates_and_dedicated_configuration#graph for details.',
      graphRagMethod: 'Method',
      graphRagMethodTip: `
      Light: (Default) Use prompts provided by github.com/HKUDS/LightRAG to extract entities and relationships. This option consumes fewer tokens, less memory, and fewer computational resources.</br>
      General: Use prompts provided by github.com/microsoft/graphrag to extract entities and relationships.</br>
      NER: Use spaCy NER and rule-based keyword extraction to extract entities and relationships. No LLM is required for extraction itself, making it fast and resource-efficient.`,
      graphRagBatchChunkTokenSize: 'Batch chunk token size',
      graphRagBatchChunkTokenSizeTip:
        'The token limit for each batch of chunks sent to the LLM for knowledge graph entity and relation extraction. Not applied to NER.',
      resolution: 'Entity resolution',
      resolutionTip: `An entity deduplication switch. When enabled, the LLM will combine similar entities - e.g., '2025' and 'the year of 2025', or 'IT' and 'Information Technology' - to construct a more accurate graph`,
      community: 'Community reports',
      communityTip:
        'In a knowledge graph, a community is a cluster of entities linked by relationships. You can have the LLM generate an abstract for each community, known as a community report. See here for more information: https://www.microsoft.com/en-us/research/blog/graphrag-improving-global-search-via-dynamic-community-selection/',
      theDocumentBeingParsedCannotBeDeleted:
        'The document being parsed cannot be deleted',
      lastWeek: 'from last week',
      top: 'Top',
    },
    chunk: {
      imageDescription: 'Image description',
      documentFigure: 'Document figure',
      figureUnavailable: 'Image unavailable',
      fullFigureContent: 'Show full chunk',
      noChange: 'No changes were made; nothing was submitted.',
      processingTip:
        'Submitted. The chunk is being processed in the background.',
      type: 'Type',
      copyChunkId: 'Copy chunk ID',
      docType: {
        image: 'Image',
        table: 'Table',
        text: 'Text',
      },
      size: 'Size',
      uploadedTime: 'Uploaded time',
      chunk: 'Chunk',
      chunks: 'Chunks',
      createChunk: 'Create chunk',
      editChunk: 'Edit chunk',
      bulk: 'Bulk',
      selectAll: 'Select page',
      enabledSelected: 'Enable selected',
      disabledSelected: 'Disable selected',
      deleteSelected: 'Delete selected',
      all: 'All',
      enabled: 'Enabled',
      disabled: 'Disabled',
      keyword: 'Keyword',
      image: 'Image',
      imageUploaderTitle: 'Upload a new image to update this image chunk',
      function: 'Function',
      chunkMessage: 'Please input value!',
      full: 'Full text',
      ellipse: 'Ellipse',
      graph: 'Knowledge graph',
      mind: 'Mind map',
      question: 'Question',
      questionTip: `If there are given questions, the embedding of the chunk will be based on them.`,
      chunkResult: 'Chunk result',
      chunkResultTip: `View the chunked segments used for embedding and retrieval.`,
      representation: 'Representation',
      representationKinds: {
        knowledge_graph: 'Knowledge graph',
        mind_map: 'Mind map',
        page_index: 'Page index',
        tree: 'Tree',
        raptor: 'RAPTOR',
      },
      enable: 'Enable',
      disable: 'Disable',
      delete: 'Delete',
    },
    chat: {
      chatSupport: 'Chat Support',
      replyInstantly: 'We typically reply instantly',
      typeYourMessage: 'Type your message...',
      acceptPrediction:
        'Use suggested draft (Tab or →). Press Esc to dismiss. {{suggestion}}',
      messagePlaceholder: 'Type your message here...',
      addPhotosAndFiles: 'Add photos and files',
      exit: 'Exit',
      multipleModels: 'Multiple models',
      applyModelConfigs:
        'Use this model and its settings in single-model Chat.',
      conversations: 'Conversations',
      chatApps: 'Chat apps',
      newConversation: 'New conversation',
      createAssistant: 'Create an assistant',
      assistantSetting: 'Assistant settings',
      promptEngine: 'Prompt engine',
      modelSetting: 'Model settings',
      chat: 'Chat',
      newChat: 'New chat',
      send: 'Send',
      sendPlaceholder: 'Message the assistant...',
      chatConfiguration: 'Chat configuration',
      chatConfigurationDescription:
        ' Set up a chat assistant for your selected datasets (datasets) here! 💕',
      assistantName: 'Assistant name',
      assistantNameMessage: 'Assistant name is required',
      namePlaceholder: 'e.g. Resume Jarvis',
      assistantAvatar: 'Assistant avatar',
      language: 'Language',
      emptyResponse: 'Empty response',
      emptyResponseTip: `Set this as a response if no results are retrieved from the datasets for your query, or leave this field blank to allow the LLM to improvise when nothing is found. This setting only takes effect when Thinking Mode is set to Naive.`,
      emptyResponseMessage: `Empty response will be triggered when nothing relevant is retrieved from datasets. You must clear the 'Empty response' field if no dataset is selected.`,
      emptyResponsePlaceholder:
        'The answer you are looking for is not found in the dataset!',
      setAnOpener: 'Opening greeting',
      setAnOpenerInitial: `Hi! I'm your assistant. What can I do for you?`,
      setAnOpenerTip: 'Set an opening greeting for users.',
      knowledgeBases: 'Datasets',
      knowledgeBasesPlaceholder: 'Select value',
      knowledgeBasesMessage: 'Please select',
      datasetUnavailable:
        'The selected dataset is unavailable (deleted or has no chunks), please re-select',
      knowledgeBasesTip:
        'Select the datasets to associate with this chat assistant. An empty dataset will not appear in the dropdown list.',
      knowledgeLayer: 'Knowledge layer',
      knowledgeLayerTip:
        'Reads the assertions compiled in a knowledge dataset (entities and relations) with their verbatim quotations. The datasets above answer "how is this worded in the documents"; this layer answers "what does the model declare". Both can be in force at once.',
      knowledgeLayerMode: 'How it applies',
      knowledgeLayerModeInherit: 'Follow the template',
      knowledgeLayerModeOn: 'On',
      knowledgeLayerModeOff: 'Off',
      knowledgeLayerModeHint:
        'Follow the template: the default declared on the agentic template decides. On: this assistant overrides it. Off: it does not apply even when the template declares one.',
      knowledgeLayerAgenticHint:
        'When the knowledge layer is on, the turn runs in agentic mode: even with the Naive reasoning level, the agent executes it (it calls tools and attaches a knowledge-layer receipt).',
      knowledgeLayerActiveHint:
        'Knowledge layer is on · this turn runs in agentic mode',
      knowledgeLayerModel: 'Ontology model',
      knowledgeLayerModelPlaceholder: 'Select a model',
      knowledgeLayerModelEmpty:
        'No ontology model yet — create and publish one in the compilation templates first',
      knowledgeLayerModelPublishedVersion: 'Published version v{{version}}',
      knowledgeLayerModelNeverPublished:
        'Never published: no readable declaration snapshot',
      knowledgeLayerVersion: 'Model version',
      knowledgeLayerVersionTip:
        'Pinning a published version keeps later publishes from changing this assistant; following the published version always uses the current one.',
      knowledgeLayerVersionFollowPublished: 'Follow the published version',
      knowledgeLayerVersionCurrent: 'v{{version}} (current)',
      knowledgeLayerKnowledgeScope: 'Knowledge datasets',
      knowledgeLayerKnowledgeScopeTip:
        'The datasets that hold the compiled rows. They are usually not the conversation datasets above: the rows are written there and read only from there.',
      knowledgeLayerHypergraph: 'Hypergraph recall',
      knowledgeLayerHypergraphTip:
        'Also assemble the compiled factual blocks (hyperedge / hypernode rows) into each lookup. It gives multi-hop questions a block of facts from one place, at extra retrieval cost; it needs documents compiled after the hypergraph layer existed.',
      ontologyModelRequired:
        'Select an ontology model: without one this layer does not apply',
      ontologyKnowledgeScopeRequired:
        'Select at least one knowledge dataset: without one this layer does not apply',
      knowledgeLayerPreview: 'Try a lookup',
      knowledgeLayerPreviewTip:
        'Ask one question of the knowledge layer to see whether the model actually narrows the search and whether its quotations resolve to documents you can read. It uses the settings in this form, so you can check before saving.',
      knowledgeLayerPreviewQuestion: 'Type a question',
      knowledgeLayerPreviewRun: 'Search',
      knowledgeLayerPreviewRunning: 'Searching…',
      knowledgeLayerPreviewNeedsBinding:
        'Select a model and a knowledge dataset to try a lookup',
      ontologyPreviewFailed: 'The lookup failed',
      ontologyPreviewMatched: 'Matched {{total}} row(s)',
      ontologyPreviewModel: 'Model: {{name}} v{{version}}',
      ontologyPreviewDegrade: 'Degraded ({{code}}): {{reason}}',
      ontologyPreviewCitations:
        'Citations: {{resolvable}} readable, {{unresolvable}} not',
      ontologyPreviewUnreviewed: '{{rows}} row(s) not reviewed yet',
      ontologyReceiptRows: 'Carried {{carried}} of {{total}} row(s)',
      ontologyReceiptUncitable: '{{rows}} quotation(s) not readable',
      ontologyPreviewMissingClasses:
        'Declared without an instance: {{classes}}',
      ontologyPreviewCoverageTruncated:
        'The coverage scan was truncated ({{sampled}} rows read, limit {{limit}})',
      ontologyPreviewSuggested:
        'Constraints derived from the question: {{constraints}}',
      ontologyPreviewNoAssertion:
        'No assertion in the knowledge scope matched. That is a coverage gap, not a statement that nothing exists.',
      ontologyHypergraphSummary:
        'Factual blocks: {{blocks}} · node coverage {{percent}}%',
      ontologyHypergraphNoBlocks: 'No factual block was assembled',
      ontologyHypergraphChunks: '{{count}} source chunks',
      ontologyEvidenceStructured: 'Structured',
      ontologyEvidenceSchemaFree: 'Schema-free',
      ontologyEvidenceNone: 'No evidence',
      ontologyEvidenceStructuredHint:
        'These rows were narrowed by the declared structure and matched: they may be cited as what the model says about the question.',
      ontologyEvidenceSchemaFreeHint:
        'These rows were not narrowed by the declared structure (the reason is above). Read them as leads, not as the model\u2019s statement about the question.',
      ontologyEvidenceNoneHint:
        'The knowledge scope returned no assertion; do not answer from this layer in this turn.',
      ontologyAssertionUnreviewed: 'Not reviewed',
      ontologyAssertionUncitable: 'No citable quotation',
      system: 'System prompt',
      systemPlaceholder: `You are an intelligent assistant. Your primary function is to answer questions based strictly on the provided dataset.

**Essential Rules:**
  - Your answer must be derived **solely** from this dataset: {knowledge}.
  - **When information is available**: Summarize the content to give a detailed answer.
  - **When information is unavailable**: Your response must contain this exact sentence: "The answer you are looking for is not found in the dataset!"
  - **Always consider** the entire conversation history.`,
      systemInitialValue: `You are an intelligent assistant. Your primary function is to answer questions based strictly on the provided dataset.

      **Essential Rules:**
        - Your answer must be derived **solely** from this dataset: \`{knowledge}\`.
        - **When information is available**: Summarize the content to give a detailed answer.
        - **When information is unavailable**: Your response must contain this exact sentence: "The answer you are looking for is not found in the dataset!"
        - **Always consider** the entire conversation history.`,
      systemMessage: 'Please input!',
      knowledgePlaceholderMessage:
        'Datasets are selected but the {knowledge} placeholder is missing from the system prompt, so retrieved content cannot be injected. Add {knowledge} to the system prompt or remove the datasets.',
      systemTip:
        'Your prompts or instructions for the LLM, including but not limited to its role, the desired length, tone, and language of its answers. If your model has native support for reasoning, you can add //no_thinking add the prompt to stop reasoning.',
      topN: 'Top N',
      topNTip: `Not all chunks with similarity score above the 'similarity threshold' will be sent to the LLM. This selects 'Top N' chunks from the retrieved ones.`,
      rerankCandidatesCount: 'Rerank candidates',
      rerankCandidatesCountTip:
        'The number of candidate chunks retrieved for reranking.',
      rerankCandidatesCountValidation:
        'Rerank candidates must be greater than or equal to Top N.',
      variable: 'Variable',
      variableTip: `Used together with RAGFlow's chat assistant management APIs, variables can help develop more flexible system prompt strategies. The defined variables will be used by 'System prompt' as part of the prompts for the LLM. {knowledge} is a reserved special variable representing chunks retrieved from specified dataset(s), and all variables should be enclosed in curly braces {} in the 'System prompt'. See https://ragflow.io/docs/chat_configuration#system-prompt for details.`,
      add: 'Add',
      key: 'Key',
      variableKeyMessage: 'Please input the variable key',
      optional: 'Optional',
      operation: 'Operation',
      model: 'LLM Model',
      modelTip: 'Large language chat model',
      tokensSpent: '{{total}} tokens ({{prompt}} input, {{completion}} output)',
      cacheHit: 'Cache hit {{cached}} ({{percent}}%)',
      turnElapsed: '{{seconds}}s',
      decisionModel: 'Decision model',
      decisionModelTip:
        "Evaluates whether retrieved chunks are relevant to the user's query before passing them to the LLM. To enable this feature, configure a decision model under Settings → Model providers, then select it here. By default, no decision model is used.",
      modelMessage: 'Please select!',
      modelEnabledTools: 'Enabled tools',
      modelEnabledToolsTip:
        'Please select one or more tools for the chat model to use. It takes no effect for models not supporting tool call.',
      freedom: 'Creativity',
      improvise: 'Improvise',
      precise: 'Precise',
      balance: 'Balance',
      custom: 'Custom',
      freedomTip: `A shortcut to 'Temperature', 'Top P', 'Presence penalty', and 'Frequency penalty' settings, indicating the freedom level of the model. This parameter has three options: Select 'Improvise' to produce more creative responses; select 'Precise' (default) to produce more conservative responses; 'Balance' is a middle ground between 'Improvise' and 'Precise'.`,
      temperature: 'Temperature',
      temperatureMessage: 'Temperature is required',
      temperatureTip: `This parameter controls the randomness of the model's predictions. A lower temperature results in more conservative responses, while a higher temperature yields more creative and diverse responses.`,
      topP: 'Top P',
      topPMessage: 'Top P is required',
      topPTip:
        'Also known as "nucleus sampling", this parameter sets a threshold for selecting a smaller set of the most likely words to sample from, cutting off the less probable ones.',
      presencePenalty: 'Presence penalty',
      presencePenaltyMessage: 'Presence penalty is required',
      presencePenaltyTip:
        'This discourages the model from repeating the same information by penalizing words that have already appeared in the conversation.',
      frequencyPenalty: 'Frequency penalty',
      frequencyPenaltyMessage: 'Frequency penalty is required',
      frequencyPenaltyTip:
        'Similar to the presence penalty, this reduces the model’s tendency to repeat the same words frequently.',
      repetitionPenalty: 'Repetition penalty',
      repetitionPenaltyTip:
        'Penalizes tokens that already appeared. 1 is neutral, higher values reduce repetition. Only enable it if your provider accepts this parameter, such as vLLM.',
      maxTokens: 'Max tokens',
      maxTokensMessage: 'Max tokens is required',
      maxTokensTip: `The maximum context size of the model; an invalid or incorrect value will cause an error. `,
      maxTokensInvalidMessage: 'Please enter a valid number for Max tokens.',
      maxTokensMinMessage: 'Max tokens cannot be less than 0.',
      thinking: 'Thinking',
      thinkingMode: 'Thinking',
      thought: 'Thought',
      thinkingDefault: 'System default',
      thinkingEnabled: 'Enabled',
      thinkingDisabled: 'Disabled',
      thinkingLevelNone: 'Naive',
      thinkingLevelAgentic: 'Agentic',
      turn: {
        process: 'View work',
        reasoning: 'Reasoning',
        starting: 'Connecting',
        running: 'Working',
        stopping: 'Stopping',
        recovering: 'Checking whether the previous request stopped',
        completed: 'Completed',
        interrupted: 'Stopped',
        failed: 'Could not finish the answer',
        toolFailed: 'Failed',
        rejected: 'Request declined',
        unsaved: 'Answer could not be saved',
        attachment_unavailable:
          'Attachment unavailable. Remove it and upload again.',
        unknown: 'Delivery unconfirmed',
        elapsed: 'Worked for {{seconds}}s',
        tools: 'Tools · {{count}}',
        commands: 'Commands · {{count}}',
        command: 'command',
        commandRunning: 'Running {{command}}',
        commandCompleted: 'Ran {{command}}',
        commandFailed: 'Failed to run {{command}}',
        commandStopped: 'Stopped {{command}}',
        exitCode: 'Exit code {{code}}',
        truncated: '{{count}} steps and {{bytes}} bytes omitted',
        queue: 'Add to queue',
        localQueue: 'Queued in this tab · {{count}}',
        waiting: 'Waiting for the previous turn',
        sending: 'Sending',
        changed: 'Chat settings changed',
        useSettings: 'Use current settings',
        interrupt: 'Interrupt & send',
        interruptHint: 'Stop the current turn and send this message next',
        send: 'Send',
        sendHint: 'Send this message now',
        not_found: 'Request not found',
        check: 'Check status',
        retry: 'Retry',
        writing: 'Writing response',
        waitingInput: 'Waiting for your reply',
        retrieved: 'Retrieved sources',
        runningTool: 'Running {{tool}}',
        toolSemanticSearch: 'Semantic search',
        toolKeywordSearch: 'Keyword search',
        toolGrepChunks: 'Grep chunks',
        toolListChunks: 'List chunks',
        toolWebSearch: 'Web search',
        scrollToBottom: 'Scroll to bottom',
        generating: 'Generating',
        timeline: 'Timeline',
        timelineSearchPlaceholder: 'Search questions and answers...',
        timelineNoMatch: 'No matching questions or answers',
        editMessage: 'Edit and resend',
        editMessageHint: 'Enter to send · Esc to cancel',
        jumpToTop: 'Jump to top',
        jumpToBottom: 'Jump to latest',
      },
      naiveSettings: 'Naive',
      agenticSettings: 'Agentic',
      agenticTemplate: 'Agentic template',
      agenticTemplateTip:
        'The system template the agentic RAG agent runs with. Editing it overrides the shipped default for this chat; reset to restore it.',
      agenticTemplateTooLong: 'Template must be at most 32768 characters',
      resetToDefault: 'Reset to default',
      thinkingTip:
        'Thinking is disabled by default. Select Enabled to turn it on for models that support thinking mode.',
      quote: 'Show citations',
      quoteTip: 'Whether to display the original text as a reference.',
      selfRag: 'Self-RAG',
      selfRagTip: 'Please refer to: https://huggingface.co/papers/2310.11511',
      overview: 'Chat ID',
      pv: 'Number of messages',
      uv: 'Active user number',
      speed: 'Token output speed',
      tokens: 'Consume the token number',
      round: 'Session Interaction Number',
      thumbUp: 'customer satisfaction',
      preview: 'Preview',
      embedded: 'Embedded',
      serviceApiEndpoint: 'Service API endpoint',
      apiKey: 'API Key',
      apiReference: 'API documents',
      dateRange: 'Date range:',
      backendServiceApi: 'API server',
      createNewKey: 'Create new key',
      createdTokenTip: 'Copy the new API key now. It will not be shown again.',
      created: 'Created',
      action: 'Action',
      embedModalTitle: 'Embed into webpage',
      embedUserIdPlaceholder: 'e.g. user-001',
      embedUserIdTooltip:
        'A plain-text identifier (up to 255 characters) for the end user of the embedded page. It is appended to the embed URL as the userId parameter.',
      published: 'Published',
      publishedTooltip:
        'Use the published version for this embed. When enabled, the generated URL includes release=true.',
      embedType: 'Embed type',
      fullscreenChat: 'Fullscreen chat (traditional iframe)',
      floatingWidget: 'Floating widget (Intercom-style)',
      theme: 'Theme',
      light: 'Light',
      dark: 'Dark',
      enableStreaming: 'Enable streaming responses',
      muteWidget: 'Mute widget sounds',
      comingSoon: 'Coming soon',
      fullScreenTitle: 'Full embed',
      fullScreenDescription:
        'Embed the following iframe into your website at the desired location',
      partialTitle: 'Partial embed',
      extensionTitle: 'Chrome extension',
      tokenError: 'Please create API Key first.',
      betaError:
        'Please acquire a RAGFlow API Key from the System Settings page first.',
      searching: 'Searching...',
      parsing: 'Parsing',
      uploading: 'Uploading',
      uploadFailed: 'Upload failed',
      regenerate: 'Regenerate',
      read: 'Read content',
      tts: 'Text to speech',
      ttsTip:
        'Ensure you select a TTS model on the Settings page before enabling this toggle to play text as audio.',
      relatedQuestion: 'Related question',
      answerTitle: 'R',
      multiTurn: 'Multi-turn optimization',
      multiTurnTip:
        'This optimizes user queries using context in a multi-round conversation. When enabled, it will consume additional LLM tokens.',
      howUseId: 'How to use chat ID?',
      description: 'Description of assistant',
      descriptionPlaceholder: "I'm a chat assistant.",
      keyword: 'Keyword analysis',
      keywordTip: `Use LLM to analyze user's questions, extract keywords which will be emphasize during the relevance computation. Works well with lengthy queries but will increase response time.`,
      languageTip:
        'Allows sentence rewriting with the specified language or defaults to the latest question if not selected.',
      avatarHidden: 'Hide avatar',
      locale: 'Language',
      selectLanguage: 'Select a language',
      reasoning: 'Reasoning',
      reasoningTip: `Whether to enable a reasoning workflow during question answering, as seen in models like Deepseek-R1. When enabled, this allows the model to access external knowledge and tackle complex questions in a step-by-step manner, leveraging techniques like chain-of-thought reasoning. This approach enhances the model's ability to provide accurate responses by breaking down problems into manageable steps, improving performance on tasks that require logical reasoning and multi-step thinking.`,
      webSearch: 'Web search',
      webSearchProvider: 'Web search provider',
      webSearchProviderTip:
        'Select the service used when Internet search is enabled.',
      webSearchProviderPlaceholder: 'Select a web search provider',
      webSearchApiKeyRequired:
        'An API key is required for the selected provider — without one no Internet search happens and the switch never appears.',
      // The key field's label. {{provider}} is the provider's BRAND name, which is
      // deliberately not translated, so this single template covers all providers.
      webSearchApiKeyLabel: '{{provider}} API Key',
      // One Tip/Message pair per provider, alphabetical by provider id.
      anysearchApiKeyTip:
        'Optional. AnySearch works without a key; add a key to use your account quota. Service limits apply.',
      anysearchApiKeyMessage: 'Optional - leave blank for anonymous search',
      braveApiKeyTip:
        'When Brave Search is selected, its web results supplement dataset retrieval. Every Brave endpoint requires a key.',
      braveApiKeyMessage: 'Please enter your Brave Search API Key',
      exaApiKeyTip:
        'Required. When Exa is selected, its web results supplement dataset retrieval. A key is needed even on the free tier of 1,000 requests/month.',
      exaApiKeyMessage: 'Please enter your Exa API Key',
      firecrawlApiKeyTip:
        'When Firecrawl is selected, its search results supplement dataset retrieval. Only the search snippets are pulled, not a full page scrape.',
      firecrawlApiKeyMessage: 'Please enter your Firecrawl API Key',
      keirolabsApiKeyTip:
        'When Keirolabs is selected, its web results supplement dataset retrieval.',
      keirolabsApiKeyMessage: 'Please enter your Keirolabs API Key',
      linkupApiKeyTip:
        'When Linkup is selected, its web results supplement dataset retrieval.',
      linkupApiKeyMessage: 'Please enter your Linkup API Key',
      octenApiKeyTip:
        'When Octen is selected, its web search highlights supplement dataset retrieval.',
      octenApiKeyMessage: 'Please enter your Octen API Key',
      olostepApiKeyTip:
        'When Olostep is selected, its web results supplement dataset retrieval.',
      olostepApiKeyMessage: 'Please enter your Olostep API Key',
      parallelApiKeyTip:
        'When Parallel is selected, its search excerpts supplement dataset retrieval.',
      parallelApiKeyMessage: 'Please enter your Parallel API Key',
      perplexityApiKeyTip:
        'When Perplexity is selected, results from the Perplexity Search API supplement dataset retrieval.',
      perplexityApiKeyMessage: 'Please enter your Perplexity API Key',
      queritApiKeyTip:
        'When Querit is selected, its web search results supplement dataset retrieval.',
      queritApiKeyMessage: 'Please enter your Querit API Key',
      search1apiApiKeyTip:
        'When Search1API is selected, its web search results supplement dataset retrieval.',
      search1apiApiKeyMessage: 'Please enter your Search1API API Key',
      searchapiApiKeyTip:
        'When SearchApi is selected, its Google web search results supplement dataset retrieval.',
      searchapiApiKeyMessage: 'Please enter your SearchApi API Key',
      serplyApiKeyTip:
        'When Serply is selected, its web search results supplement dataset retrieval.',
      serplyApiKeyMessage: 'Please enter your Serply API Key',
      specstreamApiKeyTip:
        'When SpecStream is selected, its web search results supplement dataset retrieval.',
      specstreamApiKeyMessage: 'Please enter your SpecStream API Key',
      taplineApiKeyTip:
        'When Tapline is selected, its Brave web search results supplement dataset retrieval.',
      taplineApiKeyMessage: 'Please enter your Tapline API Key',
      tavilyApiKeyTip:
        'If an API Key is correctly set here, Tavily-based web searches will be used to supplement dataset retrieval.',
      tavilyApiKeyMessage: 'Please enter your Tavily API Key',
      youcomApiKeyTip:
        'Optional. You.com works without a key on its rate-limited endpoint; add a key to lift those limits.',
      youcomApiKeyMessage: 'Optional — leave blank to use the free tier',
      // Shared anchor text for every provider's "get a key" link (only the href is
      // provider-specific), so keep it provider-agnostic — do not name a provider.
      webSearchApiKeyHelp: 'How to get it?',
      crossLanguage: 'Cross-language search',
      crossLanguagePlaceholder: 'Select value',
      crossLanguageTip: `Select one or more languages for cross‑language search. If no language is selected, the system searches with the original query.`,
      createChat: 'Create chat',
      metadata: 'Meta data',
      metadataTip:
        'Metadata filtering is the process of using metadata attributes (such as tags, categories, or access permissions) to refine and control the retrieval of relevant information within a system.',
      conditions: 'Conditions',
      metadataKeys: 'Filterable items',
      addCondition: 'Add condition',
      meta: {
        disabled: 'Disabled',
        auto: 'Automatic',
        manual: 'Manual',
        semi_auto: 'Semi-automatic',
      },
      cancel: 'Cancel',
      chatSetting: 'Chat setting',
      batchDeleteSessions: 'Batch delete',
      deleteSelectedConfirm: 'Delete the selected {{count}} session(s)?',
    },
    setting: {
      gpustack: {
        serverUrl: 'GPUStack server URL',
        serverUrlTip: 'Must be reachable from the RAGFlow container.',
        loopbackWarning:
          'localhost points to the RAGFlow container itself. Use the IP address or host.docker.internal instead.',
        apiKey: 'API key',
        apiKeyTip: 'Create one in GPUStack under Access Control > API Keys.',
        apiKeyKeep: 'Leave blank to keep the saved key',
        connect: 'Connect',
        connecting: 'Connecting...',
        connected: 'Connected. {{count}} running models found.',
        connectedShort: '{{count}} running',
        errorAuth:
          'GPUStack rejected this API key. Check it under Access Control > API Keys.',
        errorUnreachable:
          'Cannot reach this server from RAGFlow. Check the URL and that the port is open to the RAGFlow container.',
        errorOther: 'Could not list models: {{message}}',
        emptyTitle: 'No running models found',
        emptyBody:
          'GPUStack only exposes models that are running and have a route. Deploy a model with "Enable model route" turned on, then refresh.',
        emptyLink: 'Read the integration guide',
        addModels: 'Add {{count}} models',
        addSelected: 'Add {{count}} selected',
        adding: 'Adding...',
        refresh: 'Refresh',
        editInstance: 'Edit instance',
        saveInstance: 'Save instance',
        cancel: 'Cancel',
        availableTitle: 'Available in GPUStack',
        addedTitle: 'Added models',
        modelsLoadFailed:
          "Could not load this instance's models. Reload the page and try again.",
        notRunning: 'Not running',
        notRunningTip:
          'GPUStack is not serving this model right now, so calls to it will fail.',
        tokens: '{{count}} tokens',
        changeType: 'Model type for {{name}}',
        select: 'Select {{name}}',
        remove: 'Remove {{name}}',
        noAdded: 'No models added yet.',
        kind_chat: 'Chat',
        kind_vision: 'Chat + Vision',
        kind_embedding: 'Embedding',
        kind_rerank: 'Rerank',
        kind_asr: 'Speech to text',
        kind_tts: 'Text to speech',
        typeHint:
          'Types come from GPUStack. GPUStack cannot tell whether a model accepts images, so choose Chat + Vision for those.',
      },
      Verify: 'Verify',
      keyValid: 'Your API Key is valid.',
      keyInvalid: 'Your API Key is invalid.',
      enableToolCall: 'Enable tool call',
      enableToolCallTip:
        'Allow this model to call tools when the selected model type supports tool calling.',
      deleteModel: 'Delete model',
      bedrockCredentialsHint:
        'Tip: Leave ACCESS KEY / SECRET KEY blank to use AWS IAM authentication.',
      awsAuthModeAccessKeySecret: 'ACCESS KEY',
      awsAuthModeIamRole: 'IAM Role',
      awsAuthModeAssumeRole: 'Assume Role',
      awsAccessKeyId: 'AWS ACCESS KEY ID',
      awsSecretAccessKey: 'AWS SECRET ACCESS KEY',
      awsRoleArn: 'AWS Role ARN',
      awsRoleArnMessage: 'Please enter AWS Role ARN',
      awsAssumeRoleTip:
        'If you select this mode, the Amazon EC2 instance will assume its existing role to access AWS services. No additional credentials are required.',
      modelEmptyTip:
        'No models available. <br>Please add models from the panel on the right.',
      sourceEmptyTip: 'No data sources added yet. Select one below to connect.',
      seconds: 'seconds',
      minutes: 'minutes',
      edit: 'Edit',
      cropTip:
        'Drag the selection area to choose the cropping position of the image, and scroll to zoom in/out',
      cropImage: 'Crop image',
      selectModelPlaceholder: 'Select model',
      configureModelTitle: 'Configure model',
      connectorNameTip: 'A descriptive name for the connector',
      syncDeletedFiles: 'Sync deleted files',
      // Data source form field labels
      dataSourceFieldName: 'Name',
      dataSourceFieldSource: 'Source',
      dataSourceFieldTenantId: 'Tenant ID',
      dataSourceFieldClientId: 'Client ID',
      dataSourceFieldClientSecret: 'Client Secret',
      dataSourceFieldFolderPathOptional: 'Folder Path',
      dataSourceFieldFolderPaths: 'Folder paths',
      dataSourceFieldIncludeSubfolders: 'Include subfolders',
      dataSourceFieldBatchSize: 'Batch Size',
      dataSourceFieldMailFolder: 'Mail Folder',
      dataSourceFieldMailboxUserIds: 'Mailbox User IDs',
      dataSourceFieldInstanceUrl: 'Instance URL',
      dataSourceFieldObjects: 'Objects',
      dataSourceFieldApiVersion: 'API Version',
      dataSourceFieldAuthMode: 'Auth Mode',
      dataSourceFieldAccountName: 'Account Name',
      dataSourceFieldAccountKey: 'Account Key',
      dataSourceFieldConnectionString: 'Connection String',
      dataSourceFieldContainerUrl: 'Container URL',
      dataSourceFieldSasToken: 'SAS Token',
      dataSourceFieldContainerName: 'Container Name',
      dataSourceFieldPrefixOptional: 'Prefix',
      dataSourceFieldFeedUrl: 'Feed URL',
      dataSourceFieldSitemapUrl: 'Sitemap URL',
      dataSourceFieldUrlFilter: 'URL filter (regex)',
      dataSourceFieldUrlExcludeFilter: 'URL exclude filter (regex)',
      dataSourceFieldFollowPdfLinks: 'Follow PDF links',
      dataSourceFieldRestrictPdfToDomain: 'Restrict PDFs to sitemap domain',
      dataSourceFieldUserAgent: 'User-Agent',
      dataSourceFieldGcsAccessKeyId: 'GCS Access Key ID',
      dataSourceFieldGcsSecretAccessKey: 'GCS Secret Access Key',
      dataSourceFieldBucketName: 'Bucket Name',
      dataSourceFieldOciNamespace: 'OCI Namespace',
      dataSourceFieldOciRegion: 'OCI Region',
      dataSourceFieldOciAccessKeyId: 'OCI Access Key ID',
      dataSourceFieldOciSecretAccessKey: 'OCI Secret Access Key',
      dataSourceFieldR2AccountId: 'R2 Account ID',
      dataSourceFieldR2AccessKeyId: 'R2 Access Key ID',
      dataSourceFieldR2SecretAccessKey: 'R2 Secret Access Key',
      dataSourceFieldNotionIntegrationToken: 'Notion Integration Token',
      dataSourceFieldRootPageId: 'Root Page ID',
      dataSourceFieldDiscordBotToken: 'Discord Bot Token',
      dataSourceFieldServerIds: 'Server IDs',
      dataSourceFieldChannels: 'Channels',
      dataSourceFieldXquikApiKey: 'Xquik API key',
      dataSourceFieldXquikQuery: 'X search query',
      dataSourceFieldXquikQueryType: 'Result order',
      dataSourceFieldXquikPageSize: 'Posts per page',
      dataSourceFieldPrimaryAdminEmail: 'Primary Admin Email',
      dataSourceFieldOauthTokenJson: 'OAuth Token JSON',
      dataSourceFieldMyDriveEmails: 'My Drive Emails',
      dataSourceFieldSharedFolderUrls: 'Shared Folder URLs',
      dataSourceFieldMoodleUrl: 'Moodle URL',
      dataSourceFieldApiToken: 'API Token',
      dataSourceFieldSlackBotToken: 'Slack Bot Token',
      dataSourceFieldSiteUrl: 'Site URL',
      dataSourceFieldWebdavServerUrl: 'WebDAV Server URL',
      dataSourceFieldUsername: 'Username',
      dataSourceFieldPassword: 'Password',
      dataSourceFieldRemotePath: 'Remote Path',
      dataSourceFieldAccessToken: 'Access Token',
      dataSourceFieldBoxOauthConfiguration: 'Box OAuth Configuration',
      dataSourceFieldFolderId: 'Folder ID',
      dataSourceFieldBaseId: 'Base ID',
      dataSourceFieldTableNameOrId: 'Table Name OR ID',
      dataSourceFieldOperatorId: 'Operator ID',
      dataSourceFieldProjectOwner: 'Project Owner',
      dataSourceFieldProjectName: 'Project Name',
      dataSourceFieldGitlabPersonalAccessToken: 'GitLab Personal Access Token',
      dataSourceFieldGitlabUrl: 'GitLab URL',
      dataSourceFieldIncludeIssues: 'Include Issues',
      dataSourceFieldWorkspaceId: 'Workspace ID',
      dataSourceFieldProjectIds: 'Project IDs',
      dataSourceFieldTeamId: 'Team ID',
      dataSourceFieldRepositoryOwner: 'Repository Owner',
      dataSourceFieldRepositoryName: 'Repository Name',
      dataSourceFieldGithubAccessToken: 'GitHub Access Token',
      dataSourceFieldHost: 'Host',
      dataSourceFieldPort: 'Port',
      dataSourceFieldMailboxes: 'Mailboxes',
      dataSourceFieldPollRange: 'Poll Range',
      dataSourceFieldZendeskDomain: 'Zendesk Domain',
      dataSourceFieldZendeskEmail: 'Zendesk Email',
      dataSourceFieldZendeskToken: 'Zendesk Token',
      dataSourceFieldTaskadeToken: 'Personal access token',
      dataSourceFieldTaskadeTokenTip:
        'Create a personal access token in Taskade under Settings > API. RAGFlow only reads with it.',
      dataSourceFieldTaskadeWorkspaceIds: 'Workspace IDs',
      dataSourceFieldTaskadeWorkspaceIdsTip:
        'Optional. Comma-separated Taskade workspace IDs. Leave blank to sync every workspace the token can read.',
      dataSourceFieldTaskadeIncludeNotes: 'Include task notes',
      dataSourceFieldTaskadeIncludeNotesTip:
        'Reads the note of every task. This needs one API request for each task, so a large workspace syncs more slowly.',
      dataSourceFieldMaydayClientId: 'Client ID',
      dataSourceFieldMaydayClientSecret: 'Client secret',
      dataSourceFieldMaydayBaseUrl: 'API base URL',
      dataSourceFieldMaydayTokenUrl: 'OAuth token URL',
      dataSourceFieldMaydayCollections: 'Collections',
      dataSourceFieldMaydayCollectionsTip:
        'Optional. Comma-separated collection IDs or names; sub-collections are included. Leave blank to sync all collections.',
      dataSourceFieldMaydayLanguages: 'Languages',
      dataSourceFieldMaydayLanguagesTip:
        'Optional. Comma-separated Mayday locales such as fr-fr or en-gb. Leave blank to sync every language that has published articles.',
      dataSourceFieldContent: 'Content',
      dataSourceFieldDatabase: 'Database',
      dataSourceFieldSqlQuery: 'SQL Query',
      dataSourceFieldContentColumns: 'Content Columns',
      dataSourceFieldMetadataColumns: 'Metadata Columns',
      dataSourceFieldIdColumn: 'ID Column',
      dataSourceFieldTimestampColumn: 'Timestamp Column',
      dataSourceFieldProjectId: 'Project ID',
      dataSourceFieldLocation: 'Location',
      dataSourceFieldServiceAccountJson: 'Service Account JSON',
      dataSourceFieldDatasetId: 'Dataset ID',
      dataSourceFieldTableId: 'Table ID',
      dataSourceFieldMaxBytesBilled: 'Max Bytes Billed',
      dataSourceFieldJobTimeout: 'Job Timeout (ms)',
      dataSourceFieldPageSize: 'Page Size',
      dataSourceFieldUseQueryCache: 'Use Query Cache',
      dataSourceFieldBaseUrl: 'Base URL',
      dataSourceFieldHttpMethod: 'HTTP Method',
      dataSourceFieldQueryParameters: 'Query Parameters',
      dataSourceFieldItemsPath: 'Items Path',
      dataSourceFieldIdField: 'ID Field',
      dataSourceFieldAuthType: 'Auth Type',
      dataSourceFieldApiKeyHeaderName: 'API Key Header Name',
      dataSourceFieldApiKeyValue: 'API Key Value',
      dataSourceFieldBearerToken: 'Bearer Token',
      dataSourceFieldTokenUrl: 'Token URL',
      dataSourceFieldScope: 'Scope',
      dataSourceFieldClientAuthMethod: 'Client authentication',
      dataSourceFieldTokenParams: 'Extra token parameters',
      dataSourceFieldContentFields: 'Content Fields',
      dataSourceFieldMetadataFields: 'Metadata Fields',
      dataSourceFieldPaginationType: 'Pagination Type',
      dataSourceFieldStartPage: 'Start Page',
      dataSourceFieldOffsetParam: 'Offset Param',
      dataSourceFieldStartOffset: 'Start Offset',
      dataSourceFieldCursorParam: 'Cursor Param',
      dataSourceFieldNextCursorJsonpath: 'Next Cursor JSONPath',
      dataSourceFieldAdvancedSettings: 'Advanced Settings',
      dataSourceFieldCustomHeaders: 'Custom Headers (JSON)',
      dataSourceFieldLimitParam: 'Limit Param',
      dataSourceFieldInitialCursor: 'Initial Cursor',
      dataSourceFieldMaxPages: 'Max Pages',
      dataSourceFieldRequestDelay: 'Request Delay (seconds)',
      dataSourceFieldPollTimestampField: 'Poll Timestamp Field',
      dataSourceFieldRequestBody: 'Request Body (POST) JSON',
      dataSourceFieldConfluenceUsername: 'Confluence Username',
      dataSourceFieldConfluenceAccessToken: 'Confluence Access Token',
      dataSourceFieldWikiBaseUrl: 'Wiki Base URL',
      dataSourceFieldIsCloud: 'Is Cloud',
      dataSourceFieldIndexMode: 'Index Mode',
      dataSourceFieldAzureDevOpsPat: 'Azure DevOps personal access token',
      dataSourceFieldAzureDevOpsBaseUrl: 'Base URL',
      dataSourceFieldAzureDevOpsOrganization: 'Azure DevOps organization',
      dataSourceFieldAzureDevOpsRepositories: 'Repositories',
      dataSourceFieldAzureDevOpsContentTypes: 'Content types',
      dataSourceOptionOrganization: 'Organization',
      dataSourceOptionCode: 'Code',
      dataSourceOptionPullRequests: 'Pull requests',
      dataSourceOptionBoth: 'Both',
      dataSourceFieldPageId: 'Page ID',
      dataSourceFieldSpaceKey: 'Space Key',
      dataSourceFieldIndexRecursively: 'Index Recursively',
      dataSourceFieldJiraUserEmail: 'Jira User Email',
      dataSourceFieldJiraUsername: 'Jira Username',
      dataSourceFieldJiraBaseUrl: 'Jira Base URL',
      dataSourceFieldProjectKey: 'Project Key',
      dataSourceFieldCustomJql: 'Custom JQL',
      dataSourceFieldAttachmentSizeLimit: 'Attachment Size Limit (bytes)',
      dataSourceFieldLabelsToSkip: 'Labels to Skip',
      dataSourceFieldCommentEmailBlacklist: 'Comment Email Blacklist',
      dataSourceFieldIncludeComments: 'Include Comments',
      dataSourceFieldIncludeAttachments: 'Include Attachments',
      dataSourceFieldMode: 'Mode',
      dataSourceFieldJiraApiToken: 'Jira API Token',
      dataSourceFieldJiraPassword: 'Jira Password',
      dataSourceFieldUseScopedToken: 'Use Scoped Token',
      dataSourceFieldRegion: 'Region',
      dataSourceFieldPrefix: 'Prefix',
      dataSourceFieldAuthentication: 'Authentication',
      dataSourceFieldAwsAccessKeyId: 'AWS Access Key ID',
      dataSourceFieldAwsSecretAccessKey: 'AWS Secret Access Key',
      dataSourceFieldRoleArn: 'Role ARN',
      dataSourceFieldAddressingStyle: 'Addressing Style',
      dataSourceFieldEndpointUrl: 'Endpoint URL',
      dataSourceFieldSeafileServerUrl: 'SeaFile Server URL',
      dataSourceFieldSyncScope: 'Sync Scope',
      dataSourceFieldAccountApiToken: 'Account API Token',
      dataSourceFieldIncludeSharedLibraries: 'Include Shared Libraries',
      dataSourceFieldLibraryToken: 'Library Token',
      dataSourceFieldLibraryId: 'Library ID',
      dataSourceFieldDirectoryPath: 'Directory Path',
      dataSourceFieldBitbucketAccountEmail: 'Bitbucket Account Email',
      dataSourceFieldBitbucketApiToken: 'Bitbucket API Token',
      dataSourceFieldWorkspace: 'Workspace',
      dataSourceFieldRepositorySlugs: 'Repository Slugs',
      dataSourceFieldProjects: 'Projects',
      dataSourceIncludePullRequests: 'Include Pull Requests',
      dataSourceIncludeMergeRequests: 'Include Merge Requests',
      dataSourceIncludeIssues: 'Include Issues',
      dataSourceIncludeCodeFiles: 'Include Code Files',
      // Data source form options
      dataSourceOptionAccountKey: 'Account Key',
      dataSourceOptionConnectionString: 'Connection String',
      dataSourceOptionSasToken: 'SAS Token',
      dataSourceOptionArticles: 'Articles',
      dataSourceOptionTickets: 'Tickets',
      dataSourceOptionNone: 'None',
      dataSourceOptionApiKeyHeader: 'API Key (Header)',
      dataSourceOptionBearerToken: 'Bearer Token',
      dataSourceOptionBasicAuth: 'Basic Auth',
      dataSourceOptionOAuth2ClientCredentials: 'OAuth 2.0 client credentials',
      dataSourceOptionClientAuthBody: 'Credentials in request body',
      dataSourceOptionClientAuthBasic: 'HTTP Basic',
      dataSourceOptionPage: 'Page',
      dataSourceOptionOffset: 'Offset',
      dataSourceOptionCursor: 'Cursor',
      dataSourceOptionEverything: 'Everything',
      dataSourceOptionSpace: 'Space',
      dataSourceOptionCloud: 'Cloud',
      dataSourceOptionServer: 'Server',
      dataSourceOptionS3Compatible: 'S3 Compatible',
      dataSourceOptionAccessKey: 'Access Key',
      dataSourceOptionIamRole: 'IAM Role',
      dataSourceOptionAssumeRole: 'Assume Role',
      dataSourceOptionVirtualHostedStyle: 'Virtual Hosted Style',
      dataSourceOptionPathStyle: 'Path Style',
      dataSourceOptionEntireAccount: 'Entire Account',
      dataSourceOptionSingleLibrary: 'Single Library',
      dataSourceOptionSpecificDirectory: 'Specific Directory',
      dataSourceOptionRepositories: 'Repositories',
      dataSourceOptionProjects: 'Projects',
      dataSourceOptionWorkspace: 'Workspace',
      // Data source validation messages
      dataSourceValidationFieldRequired: '{{label}} is required',
      dataSourceValidationMinOne: '{{label}} must be at least 1',
      dataSourceConfluenceEverythingTip:
        'This choice will index all pages the provided credentials have access to.',
      dataSourceS3AssumeRoleTip:
        'No credentials required. Uses the default environment role.',
      dataSourceS3RoleArnTip:
        'The role will be assumed by the runtime environment.',
      dataSourceS3RegionRequired: 'Region is required when using access key',
      dataSourceAzureAccountNameRequired:
        'Account name is required for account key auth',
      dataSourceAzureAccountKeyRequired:
        'Account key is required for account key auth',
      dataSourceAzureConnectionStringRequired:
        'Connection string is required for connection string auth',
      dataSourceAzureContainerUrlRequired:
        'Container URL is required for SAS token auth',
      dataSourceAzureSasTokenRequired:
        'SAS token is required for SAS token auth',
      dataSourceAzureContainerNameRequired:
        'Container name is required for this auth mode',
      dataSourceBigqueryDatasetIdRequired:
        'Dataset ID is required when not using a custom SQL Query',
      dataSourceBigqueryTableIdRequired:
        'Table ID is required when not using a custom SQL Query',
      dataSourceBigqueryQueryRequired:
        'Provide a SQL Query, or both Dataset ID and Table ID',
      dataSourceSalesforceInstanceUrlInvalid:
        'Must be a valid Salesforce domain (https://...salesforce.com)',
      dataSourceSalesforceApiVersionInvalid:
        'API version must match format like v59.0',
      // Data source detail page labels
      dataSourcePruneFreq: 'Prune Freq',
      dataSourceRefreshFreq: 'Refresh Freq',
      dataSourceTimeoutSecs: 'Timeout Secs',
      confluenceIsCloudTip:
        'Check if this is a Confluence Cloud instance, uncheck for Confluence Server/Data Center',
      confluenceWikiBaseUrlTip:
        'The Base URL of your Confluence instance (e.g., https://your-domain.atlassian.net/wiki)',
      confluenceSpaceKeyTip:
        'Optional: Specify a space key to limit syncing to a specific space. Leave empty to sync all accessible spaces. For multiple spaces, separate with commas (e.g., DEV,DOCS,HR)',
      s3PrefixTip: `Specify the folder path within your S3 bucket to fetch files from.
Example: general/v2/`,
      S3CompatibleEndpointUrlTip: `Required for S3 compatible Storage Box. Specify the S3-compatible endpoint URL.
Example: https://fsn1.your-objectstorage.com`,
      S3CompatibleAddressingStyleTip: `Required for S3 compatible Storage Box. Specify the S3-compatible addressing style.
Example: Virtual Hosted Style`,
      addDataSourceModalTitle: 'Create your {{name}} connector',
      deleteSourceModalTitle: 'Delete data source',
      deleteSourceModalContent: `
      <p>Are you sure you want to delete this data source link?</p>`,
      deleteSourceModalConfirmText: 'Confirm',
      errorMsg: 'Error message',
      newDocs: 'New docs',
      timeStarted: 'Time started',
      log: 'Log',
      rssDescription:
        'Connect to a public RSS or Atom feed and sync feed entries into your dataset.',
      confluenceDescription:
        'Integrate your Confluence workspace to search documentation.',
      filesystemDescription:
        'Index a folder on this computer in place, without copying the files.',
      s3Description:
        'Connect to your AWS S3 bucket to import and sync stored files.',
      google_cloud_storageDescription:
        'Connect your Google Cloud Storage bucket to import and sync files.',
      r2Description:
        'Connect your Cloudflare R2 bucket to import and sync files.',
      oci_storageDescription:
        'Connect your Oracle Cloud Object Storage bucket to import and sync files.',
      discordDescription:
        'Link your Discord server to access and analyze chat data.',
      notionDescription:
        'Sync pages and databases from Notion for knowledge retrieval.',
      google_driveDescription:
        'Connect your Google Drive via OAuth and sync specific folders or drives.',
      gmailDescription: 'Connect your Gmail via OAuth to sync emails.',
      webdavDescription: 'Connect to WebDAV servers to sync files.',
      webdavRemotePathTip:
        'Optional: Specify a folder path on the WebDAV server (e.g., /Documents). Leave empty to sync from root.',
      webdavCaCertPathTip:
        'Optional: Path to a CA certificate bundle mounted inside the RAGFlow container.',
      google_driveTokenTip:
        'Upload the OAuth token JSON generated from the OAuth helper or Google Cloud Console. You may also upload a client_secret JSON from an "installed" or "web" application. If this is your first sync, a browser window will open to complete the OAuth consent. If the JSON already contains a refresh token, it will be reused automatically.',
      google_drivePrimaryAdminTip:
        'Email address that has access to the Drive content being synced',
      zendeskDescription:
        'Connect your Zendesk to sync tickets, articles, and other content.',
      maydayDescription:
        'Connect your Mayday knowledge base to sync customer service articles and collections.',
      zoteroDescription:
        'Connect your Zotero library to sync PDF attachments from papers and references.',
      dataSourceFieldZoteroUserId: 'Zotero user ID',
      dataSourceFieldZoteroApiKey: 'Zotero API key',
      dataSourceFieldZoteroStorageMode: 'Attachment storage',
      dataSourceOptionZoteroCloudStorage: 'Zotero cloud',
      dataSourceOptionZoteroWebdav: 'WebDAV',
      dataSourceFieldZoteroWebdavPassword: 'WebDAV password',
      zoteroUserIdTip:
        'Your numeric Zotero user ID from https://www.zotero.org/settings/keys.',
      zoteroApiKeyTip:
        'Create a personal API key with library access at https://www.zotero.org/settings/keys.',
      zoteroStorageModeTip:
        'Choose Zotero cloud to download files via the Web API, or WebDAV if your attachments are stored on your own WebDAV server.',
      zoteroWebdavUrlTip:
        'HTTPS URL of your WebDAV server. Zotero cloud storage does not provide a hosted WebDAV endpoint.',
      zoteroWebdavUrlRequired:
        'WebDAV server URL is required when attachment storage is WebDAV.',
      dataSourceFieldZoteroWebdavUsername: 'WebDAV username',
      zoteroWebdavUsernameTip:
        'Username for WebDAV Basic authentication. This is often different from your Zotero user ID.',
      zoteroWebdavUsernameRequired:
        'WebDAV username is required when attachment storage is WebDAV.',
      zoteroWebdavPasswordTip:
        'WebDAV password from Zotero storage settings (not your Zotero account password).',
      zoteroWebdavPasswordRequired:
        'WebDAV password is required when attachment storage is WebDAV.',
      google_driveMyDriveEmailsTip:
        'Optional. Comma-separated emails whose entire "My Drive" is indexed, in addition to the shared folders below. Leave empty to sync only those folders.',
      google_driveSharedFoldersTip:
        'Comma-separated Google Drive folder links to crawl.',
      gmailPrimaryAdminTip:
        'Primary admin email with Gmail / Workspace access, used to enumerate domain users and as the default sync account.',
      gmailTokenTip:
        'Upload the OAuth JSON generated from Google Console. If it only contains client credentials, run the browser-based verification once to mint long-lived refresh tokens.',
      dropboxDescription:
        'Connect your Dropbox to sync files and folders from a chosen account.',
      teamsDescription:
        'Connect Microsoft Teams via Microsoft Graph to sync channel posts and replies.',
      teamsTenantIdTip:
        'Azure AD tenant ID. Requires an app with Team.ReadBasic.All and ChannelMessage.Read.All application permissions (admin consent).',
      slackDescription:
        'Connect your Slack workspace to sync channel messages and threads.',
      slackBotTokenTip:
        'Slack bot user OAuth token (starts with xoxb-). The app needs the channels:read, channels:history, and users:read scopes.',
      slackChannelsTip:
        'Optional: channel names to sync (e.g., general). Leave empty to sync all accessible channels.',
      sharepointDescription:
        'Connect a SharePoint site via Microsoft Graph to sync its document libraries.',
      sharepointSiteUrlTip:
        'Full URL of the SharePoint site to index, e.g. https://contoso.sharepoint.com/sites/MySite. Requires an Azure AD app with Sites.Read.All and Files.Read.All application permissions (admin consent).',
      sharepointFolderPathsTip:
        'Optional: folder paths to sync (e.g., /Shared Documents/ProjectA). Leave empty to sync the entire site.',
      sharepointIncludeSubfoldersTip:
        'Recursively sync files inside nested subfolders.',
      azureDevOpsPatTip: 'A personal access token with the Code (Read) scope.',
      azureDevOpsBaseUrlTip:
        'The Base URL of your Azure DevOps instance (e.g. https://dev.azure.com, or http://tfs.corp.local:8080/tfs for Azure DevOps Server / closed network). Defaults to https://dev.azure.com if omitted.',
      azureDevOpsOrganizationTip:
        'Organization name (e.g. "contoso"), or project collection name (e.g. "DefaultCollection"), or the full collection URL of a self-hosted Azure DevOps Server.',
      azureDevOpsProjectsTip:
        'Comma separated team project names. E.g., Project1,Project2',
      azureDevOpsRepositoriesTip:
        'Comma separated repositories. Use project/repo to disambiguate repositories that share a name.',
      azureDevOpsOrganizationScopeTip:
        'Every repository visible to the token in this organization will be indexed.',
      azureDevOpsContentTypesTip:
        'Choose what to index: source files, pull requests, or both.',
      sitemapDescription:
        'Connect a public sitemap.xml to sync the listed web pages and PDF documents into your knowledge base.',
      sitemapUrlTip:
        'URL of the sitemap.xml or sitemap index to crawl, e.g. https://example.com/sitemap.xml. Gzip-compressed .xml.gz sitemaps are supported. Sitemap indexes are followed recursively (up to 5 levels).',
      sitemapUrlFilterTip:
        'Optional regular expression. Only URLs matching it are indexed, e.g. ^https://example\\.com/docs/ to restrict the sync to a section of the site.',
      sitemapUrlExcludeFilterTip:
        'Optional regular expression. URLs matching it are skipped, including PDF links discovered inside pages, e.g. /(tags|archive)/ to exclude specific sections.',
      sitemapFollowPdfLinksTip:
        'Also index the PDF files linked from the crawled HTML pages.',
      sitemapRestrictPdfToDomainTip:
        'Only follow PDF links hosted on the same domain as the sitemap.',
      sitemapUserAgentTip:
        'User-Agent header sent with every request. Leave empty to use RAGFlow-SitemapConnector/1.0.',
      sitemapBatchSizeTip:
        'Number of pages fetched and sent to RAGFlow per batch.',
      azure_devopsDescription:
        'Connect Azure DevOps to sync repository files and pull requests.',
      bitbucketDescription: 'Connect Bitbucket to sync PR content.',
      bitbucketTopWorkspaceTip:
        'The Bitbucket workspace to index (e.g., "atlassian" from https://bitbucket.org/atlassian/workspace ).',
      bitbucketRepositorySlugsTip:
        'Comma separated repository slugs. E.g., repo-one,repo-two',
      bitbucketProjectsTip: 'Comma separated project keys. E.g., PROJ1,PROJ2',
      bitbucketWorkspaceTip:
        'This connector will index all repositories in the workspace.',
      boxDescription: 'Connect your Box drive to sync files and folders.',

      githubDescription:
        'Connect GitHub to sync pull requests and issues for retrieval.',
      airtableDescription:
        'Connect to Airtable and synchronize files from a specified table within a designated workspace.',
      gitlabDescription:
        'Connect GitLab to sync repositories, issues, merge requests, and related documentation.',
      asanaDescription:
        'Connect to Asana and synchronize files from a specified workspace.',
      taskadeDescription:
        'Connect Taskade to sync projects, with their tasks and task notes, as Markdown documents.',
      imapDescription:
        'Connect to your IMAP mailbox to sync emails for knowledge retrieval.',
      dropboxAccessTokenTip:
        'Generate a long-lived access token in the Dropbox App Console with files.metadata.read, files.content.read, and sharing.read scopes.',
      moodleDescription:
        'Connect to your Moodle LMS to sync course content, forums, and resources.',
      moodleUrlTip:
        'The Base URL of your Moodle instance (e.g., https://moodle.university.edu). Do not include /webservice or /login.',
      moodleTokenTip:
        'Generate a web service token in Moodle: Go to Site administration → Server → Web services → Manage tokens. The user must be enrolled in the courses you want to sync.',
      seafileDescription:
        'Connect to your SeaFile server to synchronise files and documents from your libraries.',
      seafileUrlTip:
        'The full URL of your SeaFile server including the protocol. Example: https://seafile.example.com - Do not include a trailing slash or any path after the domain.',
      seafileAccountScopeTip:
        'Syncs all libraries visible to the Account API Token below.',
      seafileTokenPanelHeading: 'Provide one of these authentication methods:',
      seafileTokenPanelAccountBullet: '- grants access to all your libraries.',
      seafileTokenPanelLibraryBullet:
        '— scoped to a single library only (more secure).',
      seafileValidationAccountTokenRequired:
        'Account API Token is required for Entire Account scope',
      seafileValidationTokenRequired:
        'Provide either an Account API Token or a Library Token',
      seafileValidationLibraryIdRequired: 'Library ID is required',
      seafileValidationDirectoryPathRequired: 'Directory Path is required',
      seafileSyncScopeTip:
        'Controls what gets synchronised: ' +
        '(1) Entire Account - Syncs all libraries your token has access to. Requires an Account API Token. ' +
        '(2) Single Library - Syncs all files within one specific library. Requires the Library ID and either an Account API Token or a Library API Token. ' +
        '(3) Specific Directory - Syncs only files within a specific folder inside a library. Requires the Library ID, the folder path within that library, and either an Account API Token or a Library API Token.',
      seafileTokenTip:
        'Your account-level SeaFile API token. ' +
        'Grants access to all libraries visible to your account. ' +
        'Required when sync scope is "Entire Account". ' +
        'For "Single Library" or "Specific Directory" you can use this token or a Library API Token instead.',
      seafileRepoTokenTip:
        'A library-scoped API token that only grants access to one specific library. ' +
        'Can be used instead of the Account API Token for "Single Library" and "Specific Directory" sync scopes.',
      seafileRepoIdTip:
        'The unique identifier (UUID) of the SeaFile library you want to synchronise. ' +
        'You can find it in your browser address bar when you open the library in the SeaFile web interface. ' +
        'Example: 7a9e1b3c-4d5f-6a7b-8c9d-0e1f2a3b4c5d. ' +
        'Required when sync scope is "Single Library" or "Specific Directory".',
      seafileSyncPathTip:
        'The absolute path of the folder to synchronise within the library specified by the Library ID above. ' +
        'Must start with a forward slash. ' +
        'All files and subfolders under this path will be included recursively. ' +
        'Example: /Documents/Reports. ' +
        'Important: The folder must exist inside the specified library. ' +
        'Paths outside the library are not supported. ' +
        'Only used when sync scope is "Specific Directory".',
      seafileIncludeSharedTip:
        'When enabled, libraries that other users have shared with you are included in the synchronisation. ' +
        'When disabled, only libraries owned by your account are synchronised. ' +
        'Only applies when sync scope is "Entire Account".',
      seafileBatchSizeTip:
        'The number of documents processed and returned per batch during synchronisation. ' +
        'A smaller value uses less memory but may be slower overall. ' +
        'Default: 100.',
      jiraDescription:
        'Connect your Jira workspace to sync issues, comments, and attachments.',
      jiraBaseUrlTip:
        'Base URL of your Jira site (e.g., https://your-domain.atlassian.net).',
      jiraProjectKeyTip:
        'Optional: limit syncing to a single project key (e.g., ENG).',
      jiraJqlTip:
        'Optional JQL filter. Leave blank to rely on project/time filters.',
      jiraBatchSizeTip:
        'Maximum number of issues requested from Jira per batch.',
      jiraCommentsTip:
        'Include Jira comments in the generated markdown document.',
      jiraAttachmentsTip:
        'Download attachments as separate documents during sync.',
      jiraAttachmentSizeTip:
        'Attachments larger than this number of bytes will be skipped.',
      jiraLabelsTip:
        'Labels that should be skipped while indexing (comma separated).',
      jiraBlacklistTip:
        'Comments whose author email matches these entries will be ignored.',
      jiraScopedTokenTip:
        'Enable this when using scoped Atlassian tokens (api.atlassian.com).',
      jiraEmailTip: 'Email associated with the Jira account/API token.',
      jiraTokenTip:
        'API token generated from https://id.atlassian.com/manage-profile/security/api-tokens.',
      jiraPasswordTip:
        'Optional password for Jira Server/Data Center environments.',
      mysqlDescription:
        'Connect to MySQL database to sync data from tables using SQL queries.',
      mysqlQueryTip:
        'SQL query to extract data from your database (e.g., SELECT * FROM products WHERE status = "active").',
      mysqlContentColumnsTip:
        'Comma-separated column names whose values will be combined as document content for vectorization.',
      mysqlMetadataColumnsTip:
        'Comma-separated column names to store as document metadata (not vectorized, but searchable).',
      mysqlIdColumnTip:
        'Column to use as unique document ID. If not specified, a hash of the content will be used.',
      mysqlTimestampColumnTip:
        'Datetime/timestamp column for incremental sync. Only rows modified after the last sync will be fetched.',
      mysqlFileExtensionTip:
        'The extension used for documents synced from this source (default: .txt). Since each row is saved as one file, when set to .html or .md, select only content columns that are purely HTML or Markdown.',
      postgresqlDescription:
        'Connect to PostgreSQL database to sync data from tables using SQL queries.',
      postgresqlQueryTip:
        "SQL query to extract data from your database (e.g., SELECT * FROM products WHERE status = 'active').",
      postgresqlContentColumnsTip:
        'Comma-separated column names whose values will be combined as document content for vectorization.',
      postgresqlMetadataColumnsTip:
        'Comma-separated column names to store as document metadata (not vectorized, but searchable).',
      postgresqlIdColumnTip:
        'Column to use as unique document ID. If not specified, a hash of the content will be used.',
      postgresqlTimestampColumnTip:
        'Datetime/timestamp column for incremental sync. Only rows modified after the last sync will be fetched.',
      postgresqlFileExtensionTip:
        'The extension used for documents synced from this source (default: .txt). Since each row is saved as one file, when set to .html or .md, select only content columns that are purely HTML or Markdown.',
      bigqueryDescription:
        'Connect to Google BigQuery to sync rows from a table or a custom GoogleSQL query.',
      bigqueryProjectIdTip:
        'GCP project that owns the query jobs (e.g. my-gcp-project).',
      bigqueryLocationTip:
        'Default location for the client and query jobs, such as US or EU. Leave empty to let BigQuery infer it.',
      bigqueryServiceAccountJsonTip:
        'Service account key JSON with BigQuery access. Paste the full key file contents.',
      bigqueryDatasetIdTip:
        'Dataset id for table mode. Required together with Table ID when no SQL query is provided.',
      bigqueryTableIdTip:
        'Table id for table mode. Required together with Dataset ID when no SQL query is provided.',
      bigqueryQueryTip:
        'Custom GoogleSQL query. Takes precedence over Dataset ID and Table ID. Standard SQL only.',
      bigqueryContentColumnsTip:
        'Comma-separated column names whose values will be combined as document content for vectorization.',
      bigqueryMetadataColumnsTip:
        'Comma-separated column names to store as document metadata (not vectorized, but searchable).',
      bigqueryIdColumnTip:
        'Column to use as unique document ID. If not specified, a hash of the content will be used.',
      bigqueryTimestampColumnTip:
        'Timestamp, datetime, date, or numeric column for incremental sync. Only rows newer than the last sync will be fetched.',
      bigqueryMaximumBytesBilledTip:
        'Hard cost guard applied to every query job, in bytes. Defaults to 1 GiB.',
      bigqueryJobTimeoutMsTip:
        'Optional per-query job timeout in milliseconds.',
      rest_apiDescription:
        'Connect any REST API endpoint as a data source using a flexible, configuration-driven connector.',
      xquikDescription:
        'Search X posts with Xquik and sync matching posts into a knowledge base.',
      xquikApiKeyTip:
        'Create an Xquik API key and store it only in this password field.',
      xquikQueryTip:
        'Use keywords, hashtags, or X search operators such as from:username.',
      xquikPageSizeTip:
        'Maximum posts requested per API page. Each returned post uses 1 Xquik credit.',
      xquikMaxPagesTip:
        'Stop each sync after this many pages to bound API usage.',
      xquikPageSizeValidation: 'Posts Per Page must be from 1 to 10000.',
      xquikMaxPagesValidation: 'Max Pages must be from 1 to 1000.',
      onedriveDescription:
        'Connect OneDrive or OneDrive for Business to index files and folders via Microsoft Graph delta queries.',
      onedriveTenantIdTip:
        'Azure Active Directory tenant ID (Directory ID) of the Microsoft 365 organisation.',
      onedriveClientIdTip:
        'Application (client) ID of the Azure AD app registration with Files.Read.All permission.',
      onedriveClientSecretTip:
        'Client secret value generated in the Azure AD app registration.',
      onedriveFolderPathTip:
        'Optional sub-folder path to limit indexing (e.g. /Documents/Reports). Leave blank to index the entire drive.',
      outlookDescription:
        'Connect Outlook / Microsoft 365 mailboxes and index messages via Microsoft Graph delta queries.',
      outlookTenantIdTip:
        'Azure Active Directory tenant ID (Directory ID) of the Microsoft 365 organisation.',
      outlookClientIdTip:
        'Application (client) ID of the Azure AD app registration with Mail.Read permission.',
      outlookClientSecretTip:
        'Client secret value generated in the Azure AD app registration.',
      outlookFolderTip:
        'Mail folder to sync (e.g. inbox, sentitems, archive). Defaults to inbox.',
      outlookUserIdsTip:
        'Comma-separated UPNs or object IDs of mailboxes to sync. Leave blank to sync every mailbox in the tenant (requires User.Read.All).',
      salesforceDescription:
        'Connect a Salesforce org and index CRM records (Accounts, Contacts, Opportunities, Cases, Knowledge articles) via SOQL with incremental sync.',
      salesforceInstanceUrlTip:
        'Salesforce org URL, e.g. https://your-domain.my.salesforce.com (no trailing slash).',
      salesforceClientIdTip:
        'Consumer Key of a Connected App with Client Credentials Flow enabled and the api scope.',
      salesforceClientSecretTip:
        'Consumer Secret of the Connected App used for client-credentials authentication.',
      salesforceObjectsTip:
        'Comma-separated SObject API names to index. Defaults to Account, Contact, Opportunity, Case, Knowledge__kav.',
      salesforceApiVersionTip:
        'Salesforce REST API version (e.g. v59.0). Use the version your org supports.',
      azure_blobDescription:
        'Index blobs from an Azure Blob Storage container into a knowledge base. Supports account-key, connection-string, and SAS-token auth. Unchanged blobs are skipped via ETag fingerprinting.',
      azureBlobAuthModeTip:
        'Choose the authentication method. Account Key and Connection String require container_name; SAS Token requires container_url + sas_token.',
      azureBlobAccountNameTip:
        'Azure storage account name (e.g. mystorageaccount). Required for account-key auth.',
      azureBlobAccountKeyTip:
        'Storage account access key (Base64-encoded). Required for account-key auth.',
      azureBlobConnectionStringTip:
        'Full Azure Storage connection string (DefaultEndpointsProtocol=https;AccountName=...;...). Required for connection-string auth.',
      azureBlobContainerUrlTip:
        'Full HTTPS URL of the container (e.g. https://account.blob.core.windows.net/container). Required for SAS-token auth.',
      azureBlobSasTokenTip:
        'SAS query string (without the leading "?"). Required for SAS-token auth.',
      azureBlobContainerNameTip:
        'Name of the container to index. Required for account-key and connection-string auth.',
      azureBlobPrefixTip:
        'Optional blob name prefix to limit indexing to a virtual folder (e.g. documents/reports/). Leave blank to index the entire container.',
      restApiQueryParamsTip:
        'Key=value pairs (one per line) sent as URL query parameters. Use this instead of embedding params in the URL.',
      restApiHeadersTip:
        'Optional JSON object of additional HTTP headers to send with every request.',
      restApiItemsPathTip:
        'Field name or JSONPath to the array of items in the response. Leave empty to auto-detect (tries "items", "results", "data", etc.).',
      restApiIdFieldTip:
        'Field path within each item used to build a stable document ID. Leave empty to auto-generate from content hash.',
      restApiContentFieldsTip:
        'Comma-separated list of item fields to concatenate into the document content.',
      restApiMetadataFieldsTip:
        'Comma-separated list of item fields to store as metadata.',
      restApiNextCursorPathTip:
        'JSONPath expression that resolves to the next-page cursor in the API response.',
      restApiPollTimestampFieldTip:
        'Field path in each item that represents the last updated time, used for incremental sync.',
      restApiRequestBodyTip:
        'Optional JSON body to send for POST requests. Used together with query params and pagination.',
      restApiRequestDelayTip:
        'Delay in seconds between consecutive page requests. Helps avoid rate limiting from the API. Set to 0 to disable.',
      restApiValidationApiKeyRequired:
        'API Key is required when Auth Type is API Key (Header).',
      restApiValidationApiKeyHeaderNameRequired:
        'API Key header name is required when Auth Type is API Key (Header).',
      restApiValidationBearerTokenRequired:
        'Bearer token is required when Auth Type is Bearer Token.',
      restApiValidationBasicUsernameRequired:
        'Username is required when Auth Type is Basic Auth.',
      restApiValidationBasicPasswordRequired:
        'Password is required when Auth Type is Basic Auth.',
      restApiValidationTokenUrlRequired:
        'Token URL is required when auth type is OAuth 2.0 client credentials.',
      restApiValidationClientIdRequired:
        'Client ID is required when auth type is OAuth 2.0 client credentials.',
      restApiValidationClientSecretRequired:
        'Client secret is required when auth type is OAuth 2.0 client credentials.',
      restApiTokenUrlTip:
        'OAuth 2.0 token endpoint. RAGFlow exchanges the client ID and secret here for an access token and requests a new one before it expires. The token URL and base URL must use HTTPS.',
      restApiScopeTip:
        'Optional space-separated scopes to request with the access token.',
      restApiTokenParamsTip:
        'Optional extra token request parameters as key=value, one per line, such as audience.',
      restApiTestConnection: 'Test connection',
      restApiTestSuccess: 'REST API connector validated successfully.',
      restApiTestFailed:
        'REST API connector validation failed. Please check your configuration and logs.',
      dataSourceTestConnection: 'Verify',
      dataSourceTestSuccess: 'Data source connection validated successfully.',
      dataSourceTestFailed:
        'Data source connection validation failed. Please check your configuration and logs.',
      dataSourceCategories: {
        knowledgeAndLearning: 'Knowledge & learning',
        fileStorage: 'File storage',
        objectStorage: 'Object storage',
        messagingAndEmail: 'Messaging & email',
        developmentAndProjectManagement: 'Development & project management',
        businessApplications: 'Business applications',
        databasesAndApis: 'Databases & APIs',
        webAndSocial: 'Web & social',
        other: 'Other',
      },
      datasourceDescription: 'Manage your data source and connections',
      chatChannels: 'Chat channels',
      chatChannelsDescription: 'Manage your chat channel bots and credentials',
      channelEmptyTip:
        'No chat channels added yet. Select one below to connect.',
      availableChannels: 'Available channels',
      availableChannelsDescription: 'Select a chat channel to add',
      addChannelModalTitle: 'Add {{name}} bot',
      editChannelModalTitle: 'Edit {{name}} bot',
      deleteChannelModalTitle: 'Delete chat channel',
      deleteChannelModalContent:
        'Are you sure you want to delete this chat channel bot? This action cannot be undone.',
      connectDialog: 'Connect assistant or Agent',
      connectDialogTitle: 'Connect {{name}} to an assistant or Agent',
      selectDialog: 'Select an assistant or Agent',
      connectDialogTip:
        'Messages received by this channel will be answered by the connected assistant or Agent. Clear the selection to disconnect.',
      notConnected: 'No assistant or Agent connected',
      chatChannelAssistant: 'Chat assistant',
      chatChannelAgent: 'Agent',
      chatChannelChatTab: 'Chat',
      chatChannelDesc: {
        clickclack: 'Connect a ClickClack bot',
        discord: 'Connect a Discord bot',
        dingtalk: 'Connect a DingTalk bot',
        feishu: 'Connect a Feishu / Lark bot',
        googlechat: 'Connect a Google Chat bot',
        irc: 'Connect to an IRC server',
        line: 'Connect a LINE messaging bot',
        matrix: 'Connect a Matrix bot',
        mattermost: 'Connect a Mattermost bot',
        msteams: 'Connect a Microsoft Teams bot',
        nextcloud_talk: 'Connect a Nextcloud Talk bot',
        nostr: 'Connect a Nostr bot',
        qqbot: 'Connect a QQ bot',
        slack: 'Connect a Slack bot',
        synology_chat: 'Connect a Synology Chat bot',
        telegram: 'Connect a Telegram bot',
        tlon: 'Connect a Tlon (Urbit) bot',
        twitch: 'Connect a Twitch chat bot',
        wecom: 'Connect a WeCom bot',
        whatsapp: 'Connect a WhatsApp bot (QR pairing)',
        yuanbao: 'Connect a Tencent Yuanbao bot',
        zalo: 'Connect a Zalo bot',
        zalouser: 'Connect a personal Zalo account',
      },
      save: 'Save',
      search: 'Search',
      availableModels: 'Available models',
      modelTypeFilter: 'Filter by model type',
      recommended: 'Recommended',
      settings: 'Settings',
      account: 'Account',
      profile: 'Account',
      profilePage: 'Profile',
      preferences: 'Preferences',
      displayLanguage: 'Display language',
      workingDirectory: 'Working directory',
      workingDirectoryDescription:
        'Where RAGFlow keeps its database, object store and logs. Saving only records the choice: restart the app to use it.',
      workingDirectoryNoMigration:
        'Existing data is not moved. The new directory starts empty and the old one is left untouched.',
      workingDirectoryPick: 'Choose…',
      workingDirectorySave: 'Save',
      workingDirectorySaved: 'Working directory saved',
      workingDirectorySaveFailed: 'Could not save the working directory',
      workingDirectoryRestart:
        'Saved. Restart the app to use the new working directory.',
      avatar: 'Avatar',
      avatarTip: 'This will be displayed on your profile.',
      profileDescription: 'Update your photo and personal details here.',
      editName: 'Edit name',
      editTimeZone: 'Edit time zone',
      editPassword: 'Edit password',
      maxTokens: 'Max context length',
      maxTokensMessage: 'Max context length is required',
      maxTokensTip: `The maximum context size of the model; an invalid or incorrect value will cause an error. `,
      maxTokensInvalidMessage: 'Please enter a valid number for Max tokens.',
      maxTokensMinMessage: 'Max tokens cannot be less than 0.',
      password: 'Password',
      passwordDescription:
        'Please enter your current password to change your password.',
      model: 'Models',
      systemModelDescription: 'Please complete these settings before beginning',
      dataSources: 'Data sources',
      team: 'Team',
      system: 'System',
      logout: 'Log out',
      api: 'API',
      username: 'Name',
      usernameMessage: 'Please input your username!',
      usernameMaxLength: 'Name must be at most {{max}} characters.',
      usernameInvalidCharacters:
        "Name can only contain letters, numbers, spaces, and . _ ' -",
      photo: 'Your photo',
      photoDescription: 'This will be displayed on your profile.',
      colorSchema: 'Color schema',
      colorSchemaMessage: 'Please select your color schema!',
      colorSchemaPlaceholder: 'select your color schema',
      bright: 'Bright',
      dark: 'Dark',
      timezone: 'Time zone',
      timezoneMessage: 'Please input your timezone!',
      timezonePlaceholder: 'select your timezone',
      email: 'Email',
      emailDescription: 'Once registered, E-mail cannot be changed',
      currentPassword: 'Current password',
      currentPasswordMessage: 'Please input your password!',
      newPassword: 'New password',
      changePassword: 'Change password',
      newPasswordMessage: 'Please input your password!',
      newPasswordDescription:
        'Your new password must be more than 8 characters.',
      confirmPassword: 'Confirm new password',
      confirmPasswordMessage: 'Please confirm your password!',
      confirmPasswordNonMatchMessage:
        'The new password that you entered do not match!',
      cancel: 'Cancel',
      addedModels: 'Added models',
      modelsToBeAdded: 'Models to be added',
      addTheModel: 'Add',
      apiKey: 'API Key',
      apiKeyMessage: 'Please enter the API Key',
      apiKeyPlaceholder: 'Please enter the API Key',
      credentialClearToRemove:
        'Clear this field to remove the saved credential',
      apiKeyTip:
        'The API Key can be obtained by registering the corresponding LLM supplier.',
      aimlapiGetKey: 'Get API key',
      showMoreModels: 'View models',
      hideModels: 'Hide models',
      baseUrl: 'Base URL',
      baseUrlTip:
        'If your API Key is from OpenAI, just ignore it. Any other intermediate providers will give this Base URL with the API Key.',
      tongyiBaseUrlTip:
        'For Chinese users, no need to fill in or use https://dashscope.aliyuncs.com/compatible-mode/v1. For international users, use https://dashscope-intl.aliyuncs.com/compatible-mode/v1',
      siliconBaseUrlTip:
        'For Chinese users, no need to fill in or use https://api.siliconflow.cn/v1. For international users, use https://api.siliconflow.com/v1',
      tongyiBaseUrlPlaceholder: '(International users only, please see tip)',
      minimaxBaseUrlTip:
        'International users only: use https://api.minimax.io/v1',
      minimaxBaseUrlPlaceholder:
        '(International users only, fill in https://api.minimax.io/v1)',
      openaiBaseUrlPlaceholder: 'https://api.openai.com/v1',
      anthropicBaseUrlPlaceholder: 'https://api.anthropic.com/v1',
      siliconflowBaseUrlPlaceholder: 'https://api.siliconflow.cn/v1',
      groupId: 'Group ID',
      providerOrder: 'Provider order',
      paddleocrApiUrl: 'PaddleOCR API URL',
      paddleocrApiUrlMessage: 'Please input the PaddleOCR API URL!',
      paddleocrApiUrlPlaceholder:
        'e.g. https://paddleocr-server.com/layout-parsing',
      paddleocrAccessToken: 'AI Studio Access Token',
      paddleocrAccessTokenMessage: 'Access token for PaddleOCR API',
      paddleocrAccessTokenPlaceholder: 'Your AI Studio token',
      paddleocrAlgorithm: 'PaddleOCR Algorithm',
      paddleocrAlgorithmMessage: 'Please select a PaddleOCR algorithm',
      paddleocrSelectAlgorithm: 'Select Algorithm',
      mineruApiserver: 'MinerU API Server',
      mineruApiserverMessage: 'Please input the MinerU API Server URL!',
      mineruApiserverPlaceholder: 'e.g. http://host.docker.internal:9987',
      unlimitedOcrServerUrl: 'Unlimited-OCR-2 Server URL',
      unlimitedOcrServerUrlMessage:
        'Please input the Unlimited-OCR-2 Server URL!',
      unlimitedOcrServerUrlPlaceholder: 'e.g. http://127.0.0.1:18000',
      mineruApiToken: 'MinerU API token',
      mineruApiTokenPlaceholder: 'Token from mineru.net API management',
      mineruApiTokenTip:
        'When set, RAGFlow uses the official precise API (/api/v4, including vlm). Leave empty to use the no-login agent API. Not required for a self-hosted MinerU server.',
      mineruOutputDir: 'MinerU Output Directory',
      mineruOutputDirMessage: 'Please input the MinerU output directory!',
      mineruOutputDirPlaceholder: '/tmp/mineru',
      mineruBackend: 'MinerU Backend',
      mineruBackendMessage: 'Please select a MinerU backend!',
      mineruSelectBackend: 'Select processing backend',
      mineruServerUrl: 'MinerU Server URL',
      mineruServerUrlMessage: 'Please input the MinerU Server URL!',
      mineruServerUrlPlaceholder: 'e.g. http://your-vllm-server:30000',
      mineruDeleteOutput: 'Delete Output Files',
      mineruDeleteOutputMessage: 'Invalid value for delete output',
      opendataloaderApiserver: 'OpenDataLoader API Server',
      opendataloaderApiserverMessage:
        'Please input the OpenDataLoader API Server!',
      opendataloaderApiserverPlaceholder:
        'http://your-opendataloader-service:9383',
      modify: 'Modify',
      systemModelSettings: 'Set default models',
      default: 'Default',
      empty: 'No data',
      docLink: 'Documentation link',
      addInstance: 'Add instance',
      addInstanceText: 'Add instance',
      noInstancesConfigured: 'No instances configured yet.',
      editInstanceName: 'Edit instance name',
      models: 'Models',
      chatModel: 'LLM',
      chatModelTip: 'The default LLM for each newly created dataset.',
      decisionModel: 'Decision model',
      decisionModelTip:
        'The model that judges whether a retrieved passage is worth showing the LLM. Leave unset to keep the retrieved text unfiltered.',
      embeddingModel: 'Embedding',
      embeddingModelTip:
        'The default embedding model for each newly created dataset. If you cannot find an embedding model from the dropdown, check the Model providers page to see if your model provider supports this model.',
      scoringModel: 'Scoring',
      scoringModelTip:
        'The default model for Scored Switch. Only models added with the scoring type appear here.',
      img2txtModel: 'VLM',
      img2txtModelTip:
        'The default VLM for each newly created dataset. It describes a picture or video. If you cannot find a model from the dropdown, check the Model providers page to see if your model provider supports this model.',
      sequence2txtModel: 'ASR',
      sequence2txtModelTip:
        'The default ASR model for each newly created dataset. Use this model to translate voices to corresponding text.',
      rerankModel: 'Rerank',
      rerankModelTip: `The default rerank model for reranking chunks. If you cannot find a model from the dropdown, check the Model providers page to see if your model provider supports this model.`,
      ttsModel: 'TTS',
      ttsModelTip:
        'The default text-to-speech model. If you cannot find a model from the dropdown, check the Model providers page to see if your model provider supports this model.',
      ocrModel: 'OCR',
      ocrModelTip:
        'The default OCR model. If you cannot find a model from the dropdown, check the Model providers page to see if your model provider supports this model.',
      workspace: 'workspace',
      upgrade: 'Upgrade',
      addLlmTitle: 'Add LLM',
      editLlmTitle: 'Edit {{name}} model',
      editModel: 'Edit model',
      instanceName: 'Instance name',
      instanceNameMessage: 'Please input the instance name!',
      instanceNameTip:
        'A unique name to identify this provider instance under the same factory.',
      instanceNamePlaceholder: 'Please input instance name',
      instanceNameExists: 'Instance name already exists',
      noChangesToSave: 'No changes to save',
      deleteInstance: 'Delete instance',
      modelName: 'Model name',
      modelID: 'Model ID',
      modelUid: 'Model UID',
      modelNameMessage: 'Please input your model name!',
      modelType: 'Model type',
      modelTypeMessage: 'Please input your model type!',
      addLlmBaseUrl: 'Base URL',
      baseUrlNameMessage: 'Please input your Base URL',
      mwsApiUrl: 'API URL',
      mwsApiUrlMessage: 'Please enter the MWS project API URL',
      mwsApiUrlPlaceholder: 'https://gpt.mwsapis.ru/projects/<project>',
      mwsToken: 'Token',
      mwsTokenMessage: 'Please enter the MWS Token',
      mwsTokenPlaceholder: 'MWS service account API key',
      paddleocr: {
        apiUrl: 'PaddleOCR API URL',
        apiUrlPlaceholder:
          'For example: https://paddleocr-server.com/layout-parsing',
        accessToken: 'AI Studio Access Token',
        accessTokenPlaceholder: 'Your AI Studio token',
        algorithm: 'PaddleOCR Algorithm',
        selectAlgorithm: 'Select Algorithm',
        modelNamePlaceholder: 'For example: paddleocr-from-env-1',
        modelNameRequired: 'Model name is required',
        apiUrlRequired: 'PaddleOCR API URL is required',
      },
      vision: 'Does it support Vision?',
      ollamaLink: 'How to integrate {{name}}',
      FishAudioLink: 'How to use FishAudio',
      TencentCloudLink: 'How to use TencentCloud ASR',
      volcModelNameMessage: 'Please input your model name!',
      addEndpointID: 'Model ID',
      endpointIDMessage: 'Please input your Model ID of the model',
      addArkApiKey: 'VOLC ARK_API_KEY',
      ArkApiKeyMessage: 'Please input your ARK_API_KEY',
      bedrockModelNameMessage: 'Please input your model name',
      addBedrockEngineAK: 'ACCESS KEY',
      bedrockAKMessage: 'Please input your ACCESS KEY',
      addBedrockSK: 'SECRET KEY',
      bedrockSKMessage: 'Please input your SECRET KEY',
      bedrockRegion: 'AWS region',
      bedrockRegionMessage: 'Please select',
      'us-east-2': 'US East (Ohio)',
      'us-east-1': 'US East (N. Virginia)',
      'us-west-1': 'US West (N. California)',
      'us-west-2': 'US West (Oregon)',
      'af-south-1': 'Africa (Cape Town)',
      'ap-east-1': 'Asia Pacific (Hong Kong)',
      'ap-south-2': 'Asia Pacific (Hyderabad)',
      'ap-southeast-3': 'Asia Pacific (Jakarta)',
      'ap-southeast-5': 'Asia Pacific (Malaysia)',
      'ap-southeast-4': 'Asia Pacific (Melbourne)',
      'ap-south-1': 'Asia Pacific (Mumbai)',
      'ap-northeast-3': 'Asia Pacific (Osaka)',
      'ap-northeast-2': 'Asia Pacific (Seoul)',
      'ap-southeast-1': 'Asia Pacific (Singapore)',
      'ap-southeast-2': 'Asia Pacific (Sydney)',
      'ap-east-2': 'Asia Pacific (Taipei)',
      'ap-southeast-7': 'Asia Pacific (Thailand)',
      'ap-northeast-1': 'Asia Pacific (Tokyo)',
      'ca-central-1': 'Canada (Central)',
      'ca-west-1': 'Canada West (Calgary)',
      'eu-central-1': 'Europe (Frankfurt)',
      'eu-west-1': 'Europe (Ireland)',
      'eu-west-2': 'Europe (London)',
      'eu-south-1': 'Europe (Milan)',
      'eu-west-3': 'Europe (Paris)',
      'eu-south-2': 'Europe (Spain)',
      'eu-north-1': 'Europe (Stockholm)',
      'eu-central-2': 'Europe (Zurich)',
      'il-central-1': 'Israel (Tel Aviv)',
      'mx-central-1': 'Mexico (Central)',
      'me-south-1': 'Middle East (Bahrain)',
      'me-central-1': 'Middle East (UAE)',
      'sa-east-1': 'South America (São Paulo)',
      'us-gov-east-1': 'AWS GovCloud (US-East)',
      'us-gov-west-1': 'AWS GovCloud (US-West)',
      addTencentCloudSID: 'TencentCloud Secret ID',
      TencentCloudSIDMessage: 'Please input your Secret ID',
      addTencentCloudSK: 'TencentCloud SECRET KEY',
      TencentCloudSKMessage: 'Please input your SECRET KEY',
      SparkModelNameMessage: 'Please select Spark model',
      addSparkAPIPassword: 'Spark APIPassword',
      SparkAPIPasswordMessage: 'please input your APIPassword',
      addSparkAPPID: 'Spark APP ID',
      SparkAPPIDMessage: 'please input your APP ID',
      addSparkAPISecret: 'Spark API SECRET',
      SparkAPISecretMessage: 'please input your API SECRET',
      addSparkAPIKey: 'Spark APIKey',
      SparkAPIKeyMessage: 'please input your APIKey',
      yiyanModelNameMessage: 'Please input model name',
      addyiyanAK: 'yiyan API Key',
      yiyanAKMessage: 'Please input your API Key',
      addyiyanSK: 'yiyan SECRET KEY',
      yiyanSKMessage: 'Please input your SECRET KEY',
      FishAudioModelNameMessage:
        'Please give your speech synthesis model a name',
      addFishAudioAK: 'Fish Audio API Key',
      FishAudioAKMessage: 'Please input your API Key',
      addFishAudioRefID: 'FishAudio Reference ID',
      FishAudioRefIDMessage:
        'Please input the Reference ID (leave blank to use the default model).',
      GoogleModelIDMessage: 'Please input your model ID!',
      addGoogleProjectID: 'Project ID',
      GoogleProjectIDMessage: 'Please input your Project ID',
      addGoogleServiceAccountKey:
        'Service Account Key(Leave blank if you use Application Default Credentials)',
      GoogleServiceAccountKeyMessage:
        'Please input Google Cloud Service Account Key in base64 format',
      addGoogleRegion: 'Google Cloud Region',
      GoogleRegionMessage: 'Please input Google Cloud Region',
      modelProvidersWarn: `Please add both embedding model and LLM in <b>Settings > Model providers</b> first. Then, set them in 'Set default models'.`,
      apiVersion: 'API-Version',
      apiVersionMessage: 'Please input API version',
      scalewayBaseUrlPlaceholder: 'https://api.scaleway.ai/<project_id>/v1',
      scalewayBaseUrlTip:
        'Replace <project_id> with your Scaleway Project ID, or enter the URL of a dedicated deployment.',
      add: 'Add',
      updateDate: 'Date',
      role: 'State',
      invite: 'Invite member',
      inviteTip:
        'Only registered users can be invited. Please register the account before sending an invitation.',
      agree: 'Accept',
      refuse: 'Decline',
      teamMembers: 'Team members',
      joinedTeams: 'Joined teams',
      sureDelete: 'Are you sure to remove this member?',
      quit: 'Quit',
      sureQuit: 'Are you sure you want to quit the team you joined?',
      secretKey: 'SECRET KEY',
      publicKey: 'Public key',
      secretKeyMessage: 'Please enter the SECRET KEY',
      publicKeyMessage: 'Please enter the public key',
      hostMessage: 'Please enter the host',
      configuration: 'Configuration',
      langfuseDescription:
        'Traces, evals, prompt management and metrics to debug and improve your LLM application.',
      viewLangfuseSDocumentation: "View Langfuse's documentation",
      view: 'View',
      modelsToBeAddedTooltip:
        'If your model provider is not listed but claims to be "OpenAI-compatible", select the OpenAI-API-compatible card to add the relevant model(s). ',
      mcp: 'MCP',
      mineru: {
        modelNameRequired: 'Model name is required',
        apiServerRequired: 'MinerU API Server Configuration is required',
        serverUrlBackendLimit:
          'MinerU server URL is only available for vlm-http-client and hybrid-http-client backends',
        apiserver: 'MinerU API Server Configuration',
        outputDir: 'MinerU Output Directory Path',
        backend: 'MinerU Processing Backend Type',
        serverUrl: 'MinerU Server URL Address',
        deleteOutput: 'Delete Output Files After Processing',
        selectBackend: 'Select processing backend',
        backendOptions: {
          pipeline: 'Standard Pipeline Processing',
          vlmTransformers: 'Vision Language Model with Transformers',
          vlmVllmEngine: 'Vision Language Model with vLLM Engine',
          vlmHttpClient: 'Vision Language Model via HTTP Client',
          vlmMlxEngine: 'Vision Language Model with MLX Engine',
          vlmVllmAsyncEngine:
            'Vision Language Model with vLLM Async Engine (Experimental)',
          vlmLmdeployEngine:
            'Vision Language Model with LMDeploy Engine (Experimental)',
        },
      },
      somark: {
        statusSignIn: 'Authenticated by browser sign-in',
        statusApiKey: 'Authenticated by API Key',
        statusOxr: 'Using the OXR Free API, no authentication needed',
        statusNone: 'Not authenticated yet',
        statusDetail: 'Project: {{project}} · {{site}} · valid until {{date}}',
        statusExpired: 'The sign-in has ended, please sign in again',
        replaceSignIn: 'Enter an API Key and save to replace the sign-in',
        replaceByOxr:
          'Save to switch to the OXR Free API and remove the current credential',
        signInAgain: 'Sign in again',
        useApiKey: 'Use API Key',
        useOxr: 'OXR Free API',
        oxrLimits:
          'No API Key needed. Up to 10 MB / 20 pages per file; PDF, PNG, JPG, JPEG, BMP, TIF, TIFF and WebP only. It ignores page rotation and has no usage query. Use the SoMark API for larger files.',
        signInSite: 'Choose the SoMark site to sign in to',
        siteChina: 'China (somark.cn)',
        siteGlobal: 'Global (somark.ai)',
        signIn: 'Sign in to SoMark',
        signInWaiting:
          'Approve on the SoMark page. The code there must read {{code}}.',
        signInOpenPage: 'Open the page',
        signInApproved: 'Signed in to SoMark',
        signInProject: 'Signed in, project: {{project}}',
        signInDenied: 'The SoMark authorization was cancelled',
        signInExpired: 'The SoMark authorization expired, please try again',
        signInFailed: 'Could not sign in to SoMark',
        usageQuery: 'Check usage',
        usageFailed: 'Could not check the SoMark usage',
        usagePaid: 'Paid pages remaining',
        usageFreeToday: 'Free pages remaining today',
        usageFreeMonth: 'Free pages remaining this month',
        usageUsed: 'Pages used in total',
        usageOther: 'Deleted or unassigned projects',
        modelNameMessage: 'Please input your model name',
        baseUrl: 'Base URL',
        baseUrlMessage: 'Please input the Base URL',
        baseUrlPlaceholder:
          'For SoMark API, use https://somark.cn/api/v1 in mainland China; use https://somark.ai/api/v1 outside mainland China (including Taiwan, China; Hong Kong, China; Macau, China; and overseas). For a private deployment, use its Base URL',
        apiKey: 'API Key',
        apiKeyPlaceholder:
          'Required for SoMark API; optional for a private deployment',
        verifyPassed: 'Verified',
        verifyFailed: 'Verification failed',
        sectionElementFormats: 'Element Formats',
        imageFormat: 'Image Format',
        formulaFormat: 'Formula Format',
        tableFormat: 'Table Format',
        csFormat: 'Chemical Structural Formula Format',
        formatOptions: {
          url: 'URL',
          base64: 'Base64',
          none: 'None',
          latex: 'LaTeX',
          mathml: 'MathML',
          ascii: 'ASCII',
          html: 'HTML',
          markdown: 'Markdown',
          image: 'Image',
        },
        sectionFeatureConfig: 'Feature Config',
        enableInlineImage: 'Enable Inline Image',
        enableTableImage: 'Enable Table Image',
        enableImageUnderstanding: 'Enable Image Understanding',
        enableTitleLevelRecognition: 'Enable Title Level Recognition',
        enableTextCrossPage: 'Enable Text Cross Page',
        enableTableCrossPage: 'Enable Table Cross Page',
        keepHeaderFooter: 'Keep Header Footer',
        enablePageRotate: 'Enable Page Rotation',
      },
      modelTypes: {
        chat: 'Chat',
        embedding: 'Embedding',
        rerank: 'Rerank',
        sequence2text: 'ASR',
        tts: 'TTS',
        image2text: 'VLM',
        ocr: 'OCR',
        speech2text: 'ASR',
        decision: 'Decision',
        scoring: 'Scoring',
      },
      showToc: 'Show table of contents',
      hideToc: 'Hide table of contents',
      listModels: 'List models',
      allModels: 'All models',
      listModelsSearchPlaceholder: 'Search models…',
      listModelsEmpty: 'No models available',
      listModelsLoading: 'Loading models…',
      selectModelBeforeVerify:
        'Please select at least one model before verification.',
      selectModelBeforeSave:
        'Please discover and select at least one model before saving.',
      addCustomModel: 'Add custom model',
      addCustomModelTitle: 'Add custom model',
      batchAddModels: 'Add all models',
      batchRemoveModels: 'Remove all models',
      batchVerifyModels: 'Verify all models',
      moreActions: 'More actions',
      editCustomModelTitle: 'Edit model',
      modelMaxTokens: 'Max context length',
      modelFeatures: 'Model features',
      modelFeatureToolCall: 'Tool calling',
      modelFeatureImageSupport: 'Image support',
      modelFeatureImageSupportTip:
        'Scored Switch accepts images only when this is on.',
      modelFeatureBoxSupport: 'Find in image',
      modelFeatureBoxSupportTip:
        'Scored Switch can ask where something is in an image only when this is on.',
      modelFeatureYesNo: 'Yes/no questions',
      modelFeatureYesNoTip:
        'Scored Switch can ask a yes/no question and read its probability only when this is on.',
      modelFeatureLevels: 'Ordered levels',
      modelFeatureLevelsTip:
        'Scored Switch can rate the case on ordered levels only when this is on.',
      modelFeatureFields: 'Field extraction',
      modelFeatureFieldsTip:
        'Scored Switch sends typed fields and does not choose a branch only when this is on.',
      modelFeatureFieldText: 'Text fields',
      modelFeatureFieldTextTip:
        'Extract a span of text. The value may be null.',
      modelFeatureFieldDate: 'Date fields',
      modelFeatureFieldDateTip: 'Extract or calculate a date.',
      modelFeatureFieldTime: 'Time fields',
      modelFeatureFieldTimeTip: 'Extract a time of day.',
      modelFeatureFieldDateTime: 'Date and time fields',
      modelFeatureFieldDateTimeTip: 'Extract a date with a time.',
      modelFeatureFieldDuration: 'Duration fields',
      modelFeatureFieldDurationTip: 'Extract a length of time.',
      modelFeatureFieldNumber: 'Number fields',
      modelFeatureFieldNumberTip: 'Extract or calculate a number.',
      modelFeatureFieldList: 'List fields',
      modelFeatureFieldListTip: 'Extract a list of text, numbers, or dates.',
      modelFeatureFieldEstimate: 'Estimate fields',
      modelFeatureFieldEstimateTip:
        'Return a value with a middle and a low-to-high interval.',
      modelFeatureFieldForecast: 'Forecast fields',
      modelFeatureFieldForecastTip: 'Return one estimate for each future step.',
      modelFeatureFunctionCall: 'Function call',
      modelNameRequired: 'Model name is required',
      modelNameDuplicate: 'Model name already exists',
      modelTypeRequired: 'Please select at least one model type',
      modelMaxTokensMessage: 'Max tokens must be a number',
      modelMaxTokensMinMessage: 'Max tokens must be at least 0',
    },
    knowledgeCompilation: {
      // What the model produced, read from the corpus. It sits next to the
      // editor because "is this model any good" is answered by the compiled rows
      // and their source text, not by the declaration alone.
      ontologyInspect: {
        open: 'Compiled output',
        openHint: 'What this model extracted, with the source text behind it',
        saveFirst:
          'Save the model first: there is no output until a dataset has compiled with it',
        title: 'Compiled output',
        intro:
          'What this model extracted from the datasets that compile with it. Every row comes with the dataset it came from and the source text behind it.',
        scopeDataset: 'One dataset',
        scopeCorpus: 'All datasets',
        datasetsLoading: 'Loading datasets…',
        noDatasets:
          'No dataset compiles with this model yet, so there is nothing to inspect.',
        instances: 'Instances',
        assertions: 'Assertions',
        allClasses: 'All entities',
        allProperties: 'All properties',
        summary:
          '{{count}} in scope · {{datasets}} dataset(s) · model v{{version}}',
        truncated:
          'Showing a capped window, not everything in scope. Narrow the datasets or pick one class or property to see the rest.',
        skipped: 'Not read: {{ids}}',
        loading: 'Reading compiled rows…',
        empty: 'Nothing in this scope.',
        emptyHint:
          'Either these datasets have not been compiled with this model yet, or nothing here matches the current filters.',
        staleVersion:
          'Extracted by v{{version}}; the model is now v{{current}}, so this row predates it',
        evidence: 'Source text ({{count}})',
        evidenceQuotes: 'Source quotes ({{count}})',
        evidenceMissing: 'No source text recorded for this row',
        evidenceTitle: 'Source text',
        evidenceQuote: 'Quote',
        evidenceQuoteFrom: 'Quoted from {{chunk}}',
        evidenceContextGone:
          'The surrounding text is no longer available; the quote above is what the model was shown.',
        evidenceLoading: 'Loading…',
        evidenceNone:
          'No source text was recorded for this row. It was extracted before the row kept its chunks, or the text has since been deleted.',
        review: 'Review',
        reviewTitle: 'Assertion review',
        reviewIntro:
          'What this model extracted, with the text it was read from. A row is only as good as the sentence behind it: accept what the source supports, reject what it does not, and reset a verdict that was made too quickly.',
        reviewQueueEmpty:
          'Nothing to review here. Pick another status, or clear the filters.',
        reviewUnreviewed: 'Unreviewed',
        reviewAccepted: 'Accepted',
        reviewStatMissingAuth: 'Without authorization',
        reviewRejected: 'Rejected',
        reviewView_unreviewed: 'Awaiting review',
        reviewView_missing: 'Missing contract fields',
        reviewView_reviewed: 'Judged',
        reviewAccept: 'Accept',
        reviewReject: 'Reject',
        reviewReset: 'Reset',
        reviewNote: 'Rejection note',
        reviewNotePlaceholder:
          'Why these are rejected — recorded on every row the batch rejects.',
        reviewSucceeded: 'Reviewed {{count}} assertion(s)',
        reviewFailed: '{{count}} assertion(s) could not be reviewed',
        reviewNoEvidence:
          'No source text was recorded for this assertion, so it cannot be judged from here.',
        reviewProgress:
          '{{unreviewed}} unreviewed · {{conflicts}} conflict(s) on this page',
        reviewSelectAll: 'Select all on this page',
        reviewScopeDoc: 'Document',
        reviewScopeDataset: 'Dataset',
        conflict: 'Conflict',
        conflictTargets: 'Disagrees with: {{targets}}',
        conflictTypes: 'Over: {{types}}',
        actionContractTitle: 'Execution contract',
        actionContractMissingNote:
          'A missing field means the document does not state it — not that no restriction applies.',
        actionContractMissing: 'Not stated by the document',
        actionContractExplicitNone: 'Explicitly none',
        actionContractManual: 'No source quote',
        actionContractMissingAuth: '{{count}} action(s) without authorization',
        actionContractField: {
          authorization: 'Authorization',
          preconditions: 'Preconditions',
          atomic_effects: 'Atomic effects',
          follow_ups: 'Follow-ups',
          failure_policy: 'Failure policy',
          audit_required: 'Audit required',
        },
        actionContractEditTitle: 'Edit contract · {{name}}',
        actionContractEditIntro:
          'A value entered here replaces the document’s wording for that field: it becomes authoritative for execution, but no source text supports it, so it can no longer be quoted or cited. Leave a field empty to clear it.',
        actionContractEditFromDoc: 'Read from the document',
        actionContractReason: 'Reason (required, kept in the audit trail)',
        actionContractReasonRequired:
          'State why the contract is being changed.',
        actionContractNoChange: 'Nothing changed.',
        actionContractSaved: 'Contract updated.',
        actionsTitle: 'Actions',
        actionBindingUsable: 'Usable',
        actionBindingUnusable: 'Not usable',
        verdictAllow: 'Allowed',
        verdictConfirm: 'Needs a confirmation',
        verdictManual: 'Needs a person',
        verdictRefuse: 'Refused',
        reasonAllowed: 'Nothing blocks it',
        reasonActionNotFound: 'The action is not in the compiled model',
        reasonTemplateUnpublished: 'The model has not been published',
        reasonUnbound: 'No MCP tool is bound to this action',
        reasonBindingDisabled: 'The binding is switched off',
        reasonToolUnavailable: 'The tool is not on this address',
        reasonNotQACallable: 'The binding does not let an agent call it',
        reasonNotReadOnly: 'The binding is not marked read-only',
        reasonExecDisabled:
          'execution is off for this deployment (RAGFLOW_ONTOLOGY_ACTION_EXEC)',
        reasonAuthorizationMissing:
          'the contract does not say who authorises it',
        reasonAuthorizationPresent: 'The contract requires an authorisation',
        reasonPreconditionsPresent: 'The contract lists preconditions',
        actionsEmpty:
          'This model compiled no actions. An action is an instance of the `action` class.',
        actionsPickOne: 'Select an action.',
        actionUnbound: 'Not bound',
        actionToolMissing: 'Tool missing',
        actionBindingTitle: 'Binding',
        actionBindingAddress: 'MCP address',
        actionBindingPickRegistered: 'Or pick a registered server',
        actionBindingTool: 'Tool',
        actionBindingMapping: 'Argument mapping (JSON: tool argument → source)',
        actionBindingMappingHint:
          'Sources: contract.<field>, action.name|description|type, attr.<name>, literal:<json>.',
        actionBindingEnabled: 'Enabled',
        actionBindingReadOnly: 'Read-only',
        actionBindingQaCallable: 'Agent may call it',
        actionBindingRiskAck:
          'I understand: running this tool can change a system outside RAGFlow.',
        actionBindingRequired: 'Enter an MCP address and a tool first.',
        actionBindingToolsEmpty:
          'This server returned no tools; type the tool name if you know it.',
        actionBindingToolsLoading: 'Reading the tools this address exposes…',
        actionBindingToolsRefresh: 'Retry',
        actionBindingToolPick: 'Pick the tool this action calls',
        actionPrivateHostHint:
          'This deployment refuses private addresses. Set ALLOW_ANY_HOST=true in the backend environment and restart it to reach an endpoint on your own network.',
        actionBindingToolHint:
          'The list comes from the address above; the tool must be exposed by that server.',
        actionModelEndpoints:
          'MCP addresses (one per line, the first is the default)',
        actionModelEndpointsHint:
          'MCP is an external tool server (Model Context Protocol) an action can call to execute. Each binding picks one of these addresses (or enters its own); leaving it on the default means "follow the first line".',
        actionModelEndpointSaved: 'Addresses saved.',
        actionModelEndpointRequired:
          'Set at least one model MCP address above the action list first.',
        actionBindingAddressResolved: 'This action dials {{address}}',
        actionBindingRiskRequired:
          'Confirm the risk before running a tool that can change a system outside RAGFlow.',
        actionBindingDeleted: 'Binding removed.',
        actionBindingServerHint:
          'The endpoint must already be registered under User settings → MCP.',
        actionEditBinding: 'Edit binding',
        actionEditBindingTitle: 'Edit binding · {{name}}',
        actionRunTestIntro:
          'The tool is called for real and the attempt is audited, refusals included. The exact arguments the mapping produced come back with the result.',
        actionRunTestReadOnly:
          'This tool only reads: calling it cannot change anything outside RAGFlow.',
        actionRunTestResult: 'Result',
        actionClearBinding: 'Clear binding',
        actionBindingSectionTitle: 'MCP address binding',
        actionBindAction: 'Bind',
        actionBindTitle: 'Bind · {{name}}',
        actionSaveBinding: 'Save binding',
        actionSaveAndRun: 'Save and run',
        actionBindingQaCallableToggle:
          'Let an agent call this tool while answering. It still needs a read-only tool, execution switched on, and a contract that permits it.',
        actionExecDisabledNotice:
          'Execution is off for this deployment (RAGFLOW_ONTOLOGY_ACTION_EXEC), so only the binding can be saved — nothing will be called.',
        actionBindingSaved: 'Binding saved.',
        actionsTabActions: 'Actions',
        actionsTabAudit: 'Attempts ({{count}})',
        actionStatus_runnable: 'Runnable',
        actionStatus_authorization_missing: 'Authorization unclear',
        actionStatus_unbound: 'Not bound',
        actionStatus_unreviewed: 'Awaiting review',
        actionStatus_rejected: 'Rejected',
        actionStatus_blocked: 'Cannot run',
        actionStatus_manual: 'No quote',
        actionReviewLink:
          'Open the review queue filtered to this class of assertion',
        actionGroupRows: '{{rows}} rows · {{judged}} judged',
        actionScopeDoc: 'Per document',
        actionScopeDataset: 'Dataset-wide',
        reviewScopedToClass:
          'Only {{class}} assertions are in this queue: the rows and the numbers above count the same ones.',
        actionAuditIntro:
          'Every attempt, including the ones the gates refused. A refusal is a fact about the model or the binding.',
        actionAuditEmptyAll: 'No attempt has been made on this model yet.',
        actionAuditArgs: 'Arguments (names only): {{args}}',
        actionAuditConfirmed: 'Confirmed by {{by}}',
        ontologyEntityList: 'Entities ({{count}})',
        ontologyContractFields: 'Required contract fields',
        ontologyContractFieldsHint:
          'Nothing ticked means no requirement, which reads as all six. The class rule should also state that an action needs an actor and an object.',
        actionBackfill: 'Backfill old rows',
        actionBackfillDone: 'Stamped {{count}} row(s).',
        actionArgsUnmapped: 'Unmapped required arguments: {{args}}',
        actionMappingInvalid: 'The argument mapping is not valid JSON.',
        actionReason: 'Reason for running (required)',
        actionReasonRequired: 'State why this action is being run.',
        actionAudit: 'Recent attempts',
        actionAuditEmpty: 'Nobody has tried to run this action.',
      },
      ontologyModel: {
        title: 'Models',
        description:
          'Each model shows the version in force, who published it, and how many datasets compile against it. The corpus is extracted with the published version, so an edit only takes effect once it is published.',
        loading: 'Loading…',
        empty: 'No models yet. Create one from the template editor first.',
        status: {
          draft: 'Draft',
          review: 'In review',
          published: 'Published',
          retired: 'Retired',
        },
        unpublishedChanges: 'Unpublished changes',
        history: 'Versions',
        publishOrCheck: 'Publish',
        submitForReview: 'Submit for review',
        reject: 'Reject',
        retire: 'Retire',
        versionLine: 'v{{version}} · {{at}} by {{by}}',
        notPublished: 'Never published — compilation reads the draft',
        datasetCount: '{{count}} dataset(s) compiling against it',
        impactTitle: 'Datasets compiling against {{name}}',
        impactDescription:
          'Publishing a new version does not recompile these datasets. They keep the knowledge extracted under the version they last ran on until someone recompiles them.',
        impactEmpty: 'No dataset compiles against this model right now.',
        impactDocs: '{{count}} document(s)',
        openDataset: 'Open dataset',
        modelLibraryLink: 'Models & versions',
        reviewNote: 'Review note',
        editModel: 'Edit this model',
        publishChanges: 'This publish changes {{count}} declaration(s)',
        changePath: 'Path',
        changeKind: 'Change',
        changeSource: 'Authorised by',
        publishDrift:
          'What the corpus would still disagree with ({{datasets}} dataset(s))',
        driftUndeclared:
          'Undeclared classes {{before}} → {{after}} after the next compile',
        driftUnusedClasses: 'Declared classes with no instance: {{count}}',
        driftUnusedRelations: 'Declared relations with no assertion: {{count}}',
        publishDriftNote:
          'Publishing does not rewrite existing rows; the datasets have to be recompiled before these numbers move.',
        publishTitle: 'Publish {{name}}',
        publishDescription:
          'Publishing records v{{next}} and moves compilation onto it. The version in force now is v{{current}}.',
        publishNote: 'What changed',
        publishNotePlaceholder:
          'Describe the change — it is what the version list shows later.',
        cancel: 'Cancel',
        publish: 'Publish',
        publishAnyway: 'Publish anyway',
        publishSucceeded: 'Published v{{version}}',
        checkFailed: 'The pre-publish check failed.',
        publishFailed: 'Publish failed',
        reviewSubmitted: 'Submitted for review',
        reviewSubmitFailed: 'Could not submit for review',
        rejectPrompt: 'Why is this model being sent back?',
        rejected: 'Sent back to draft',
        rejectFailed: 'Could not reject the model',
        retired: 'Model retired',
        retireFailed: 'Could not retire the model',
        checking: 'Checking the model…',
        noFindings: 'No findings — nothing stands in the way of publishing.',
        blockers: '{{count}} blocking finding(s) — publishing is refused',
        warnings: '{{count}} warning(s) — publishing needs confirmation',
        historyTitle: 'Versions of {{name}}',
        historyDescription:
          'Pick a version to see what it changed against the previous one.',
        noVersions: 'This model has never been published.',
        current: 'Current',
        noChanges: 'No differences between v{{from}} and v{{to}}.',
        diffHeading: 'v{{from}} → v{{to}}',
      },
      addTemplateGroup: 'Add template',
      addTemplateGroupDescription:
        'Configure the template and save it to create a compilation template group.',
      editTemplateGroup: 'Edit template',
      deleteTemplateGroupTitle: 'Delete template group',
      deleteTemplateGroupDescription:
        'Are you sure you want to delete this template group? This action cannot be undone.',
      templateNameRequired: 'Please input template name',
      templateKindRequired: 'Please select a kind',
      builtinTemplates: 'Template',
      entitySpecification: 'Entity specification',
      relationSpecification: 'Relation specification',
      conceptSpecification: 'Concept specification',
      claimSpecification: 'Claim specification',
      fieldType: 'Type',
      fieldTypeRequired: 'Please select a type',
      description: 'Description',
      fieldDescriptionRequired: 'Please input description',
      fieldRule: 'Rule',
      fieldDomain: 'Domain (class it runs from)',
      fieldRange: 'Range (class it runs to)',
      fieldLabel: 'Label (rdfs:label)',
      fieldParent: 'Parent class (rdfs:subClassOf)',
      fieldKind: 'Property kind (object / datatype)',
      fieldDatatype: 'Datatype (literal range)',
      ontology: 'Ontology',
      ontologyInstanceCount: '{{count}} instance(s)',
      ontologySearchClass: 'Find a class…',
      ontologyGraphStats:
        '{{classes}} classes · {{properties}} properties · {{entities}} entities · {{relations}} relations',
      ontologyCountsTruncated:
        'Counts stopped at the scan cap, so they are lower bounds.',
      ontologyUnattributed:
        '{{count}} relation(s) carry no class and are off the graph.',
      ontologyDeclaredClass: 'Declared class',
      ontologyUndeclaredClass: 'Observed, not declared',
      ontologyProperties: 'Properties',
      ontologyNoProperties: 'No property touches this class.',
      ontologyAttributes: 'Attributes',
      ontologyNoAttributes: 'No datatype property is declared for it.',
      ontologyInheritedFrom: 'Inherited from {{name}}',
      ontologyInheritance: 'Inheritance',
      ontologyNoInheritance: 'No superclass and no subclass.',
      ontologyShowInheritance: 'Inheritance',
      ontologyInheritanceCount: '{{count}} inheritance link(s)',
      ontologyViewInstances: 'View instances',
      ontologyViewAssertions: 'View assertions',
      ontologyDrilldownTotal: '{{count}} row(s) in scope',
      ontologyDrilldownLoading: 'Loading…',
      ontologyDrilldownEmpty: 'Nothing compiled for this yet.',
      ontologyDrilldownMore: '{{count}} more not shown',
      ontologyGoToClass: 'Go to the other class',
      ontologyShowUndeclared: 'Show undeclared classes and properties',
      ontologyFocusedOnly: 'Only the focused class’s edges',
      ontologyNoInstancesToShow:
        'No instance of this class was compiled in this scope, so there is no list to open.',
      ontologyDrilldownFailed: 'The request failed: {{message}}',
      ontologyDrilldownLoadMore: 'Load {{count}} more',
      ontologyDrilldownAllShown: 'All {{count}} row(s) shown',
      ontologyDrilldownCapped:
        'Showing the first {{shown}} of {{total}} — open the class in a narrower scope to see the rest',
      // ABox browser: the instances and assertions one dataset scope compiled.
      ontologyInstancesEntities: 'Entities',
      ontologyInstancesRelations: 'Relations',
      ontologyInstancesEmpty: 'Nothing compiled for this filter yet.',
      ontologyInstancesNoEvidence: 'No source text was kept for this row.',
      ontologyInstancesPickOne: 'Select a row to read its source.',
      ontologyInstancesPage: 'Instances & assertions — {{name}}',
      // The editor's three workspaces. Entry and title share one name: the same
      // panel under two labels is how "Actions" and "Actions & bindings" ended
      // up looking like two different places.
      ontologyOpenInstances: 'Instances & assertions',
      // Bindings have no editor yet, so the entry names the thing on screen;
      // binding shows up as a per-action state instead.
      ontologyOpenActions: 'Actions',
      ontologyOpenAudit: 'Audit',
      ontologyOpenQuestions: 'Competency questions',
      ontologyActionsPage: 'Actions — {{name}}',
      // The two numbers are kept apart on purpose: a score does not tell an
      // author whether to widen the declaration or compile more documents.
      ontologyQuestionsPage: 'Competency questions — {{name}}',
      ontologyQuestionsSummary:
        '{{answered}} of {{total}} answerable · as of {{asOf}}',
      ontologyQuestionsUnmeasured:
        'This dataset has not been measured against the model yet.',
      ontologyQuestionsChecked:
        'Measured: {{answered}} of {{total}} answerable.',
      ontologyInsightStale:
        'The model has been published since this measurement; the numbers describe v{{version}}.',
      ontologyOpenCanvas: 'Open in canvas',
      ontologyCqRunCheck: 'Run check',
      ontologyCqCreate: 'Add question',
      ontologyCqCreateTitle: 'Add competency question',
      ontologyCqEditTitle: 'Edit competency question',
      ontologyCqEdit: 'Edit',
      ontologyCqDelete: 'Delete',
      ontologyCqId: 'ID',
      ontologyCqIdDuplicate: 'This id is already used by another question.',
      ontologyCqQuestion: 'Question',
      ontologyCqElements: 'Required elements',
      ontologyCqEmpty:
        'This model has no competency questions yet. A question is what makes the model testable: it names the elements an answer needs.',
      ontologyCqBlocked: 'Cannot answer',
      ontologyCqPartial: 'Partial',
      ontologyCqAnswerable: 'Answerable',
      ontologyCqUnmeasured: 'Not measured',
      ontologyCqProgress: '{{satisfied}}/{{required}} elements',
      ontologyCqDeclaredElements: '{{count}} required elements',
      ontologyCqObserved: '{{count}} rows',
      ontologyCqReason_undeclared: 'Not declared',
      ontologyCqReason_not_extracted: 'Declared, no rows',
      ontologyCqNotMeasuredHint:
        'Run a check to see which of these elements the corpus actually fills.',
      // The element clause does not have to be typed: the question already
      // names what it is about, and the model already knows every name.
      ontologyCqTrace: 'Re-trace from question',
      ontologyCqTraceFound:
        'Matched {{classes}} class(es), {{properties}} attribute(s), {{relations}} relation(s).',
      ontologyCqTraceEmpty:
        'Nothing in this question matches a declared name, so nothing was derived. Pick the elements below instead — the list is the model itself.',
      ontologyCqTraceUnmatched: 'Not matched: {{words}}',
      ontologyCqDeriveHint:
        'Required elements are derived from the question text: the classes, attributes and relations it names are the elements an answer needs. Edit a clause only to correct the guess.',
      ontologyCqSuggestHint:
        'Elements this model declares. Click to add or remove — nothing has to be typed as a clause.',
      ontologyCqElementsRequired:
        'No required element: without one this question cannot be checked, and its coverage would be an empty set rather than a pass.',
      ontologyCqNoElements:
        'This question declares no required element, so nothing measures whether the model can answer it.',
      ontologyCqDerive: 'Derive elements',
      ontologyCqDerived: 'Required elements derived and saved.',
      ontologyCqStaleElements:
        'This list was typed before elements were derived and no longer matches the question. Edit the question or press Re-trace to replace it.',
      ontologyCqLocate: 'Locate {{name}} in canvas',
      ontologyCqRunEvidence: 'Run and show evidence',
      ontologyCqEvidence:
        'Measured on {{label}} · {{satisfied}}/{{required}} elements satisfied',
      ontologyCqSnapshot: 'v{{version}} · {{asOf}}',
      ontologyCqGrammarHint:
        'Elements are derived from the question text as {{grammar}}. A leading ? marks an optional element and does not lower coverage.',
      ontologyDrift: 'Schema drift',
      ontologyChangeUnpublished: 'Unpublished',
      ontologyChangeCount: '{{count}} change(s) in the draft',
      ontologyChangeView: 'View changes',
      ontologyChangeSubmit: 'Submit for review',
      ontologyChangeRecompileNote:
        'Publishing is not enough: this dataset has to be recompiled before these rows change.',
      ontologyChangeTitle: 'Changes in the draft',
      ontologyChangeDescription:
        'The draft against the published version. Publishing makes it the version the next compile reads; this dataset still holds the rows the previous one produced.',
      ontologyChangeEmpty: 'The draft has no unpublished changes.',
      ontologyChangePath: 'Path',
      ontologyChangeKind: 'Change',
      ontologyChangeSource: 'Authorised by',
      ontologyChangeSubmitted: 'Submitted for review',
      ontologyChangeSubmitFailed: 'Could not submit for review',
      ontologyDriftTruncated: 'Partial scan',
      ontologyDriftUnmeasured:
        'This dataset has not been measured against the model yet. A check compares the compiled rows with the declaration.',
      ontologyDriftRunning: 'Measuring...',
      ontologyDriftDraftPending:
        'The draft has unpublished edits. Only a published version is compiled, so recompiling changes nothing until you publish.',
      ontologyDriftDone:
        'Measured {{entities}} entities and {{relations}} relations.',
      ontologyDriftFailed: 'Measurement failed.',
      ontologyDriftDeclare: 'Declare {{name}}',
      ontologyDriftRemoveClass: 'Delete class',
      ontologyDriftRemoveProperty: 'Delete relation',
      ontologyDriftDescribe: 'Describe',
      ontologyDriftDescribeClassTitle: 'Describe “{{name}}”',
      ontologyDriftDescribeClassDescription:
        'A class with no instances is usually under-described: the description reaches the extraction prompt, so extraction starts looking for it. Delete the class instead if the corpus really has none.',
      ontologyDriftDescribeTitle: 'Describe {{name}}',
      ontologyDriftDescribeDescription:
        'Fill rate rises when extraction knows what the value looks like. Both fields below reach the prompt; required does not.',
      ontologyDriftDescribeText: 'Description',
      ontologyDriftDescribePlaceholder:
        'e.g. the date payment is due, as written in the contract',
      ontologyDriftEnumLabel: 'Allowed values (comma separated, optional)',
      ontologyDriftDescribeRequired:
        'Write a description or a value set: nothing else on an attribute reaches the prompt.',
      ontologyDriftDescribeConfirm: 'Write to draft',
      ontologyDriftRemoveClassTitle: 'Delete class “{{name}}”?',
      ontologyDriftRemoveClassBody:
        'Properties that pointed at it keep their other end; they will show up as having a missing endpoint instead.',
      ontologyDriftRemovePropertyTitle: 'Delete relation “{{name}}”?',
      ontologyDriftRemovePropertyBody:
        'Only the declaration goes; assertions already in the corpus stay as they are.',
      ontologyDriftFixHint:
        'Each action writes to the draft. These rows keep describing the published version until it is published and recompiled.',
      ontologyDriftFixApplied:
        'Written to the draft. Publish it and recompile this dataset — these rows describe the published version.',
      ontologyDriftFixNoChange:
        'The draft already says this; nothing was written.',
      ontologyDriftRemoveConfirm: 'Delete from draft',
      ontologyDriftTitle: 'Schema drift',
      ontologyDriftFindingsCount: '{{count}} findings',
      ontologyDriftGroupUndeclared: 'Not declared',
      ontologyDriftGroupUnused: 'Declared, zero instances',
      ontologyDriftGroupFields: 'Attribute fill problems',
      ontologyDriftRowEntities: '{{count}} rows',
      ontologyDriftUndeclaredField:
        'Field {{field}} filled in {{percent}} · the class is not declared',
      ontologyDriftUndeclaredNoField:
        'These rows carry a type the model does not declare',
      ontologyDriftUnusedWhy: 'Declared, but none of the {{count}} rows is one',
      ontologyDriftRelationUnusedWhy: 'Declared, but produced no assertion',
      ontologyDriftSeeSamples: 'See these {{count}}',
      ontologyDriftSampleEmpty: 'No rows loaded for this class.',
      ontologyDriftSnapshot: 'Snapshot v{{version}}',
      ontologyDriftDismiss: 'Ignore with a reason',
      ontologyDriftDismissTitle: 'Set aside “{{name}}”',
      ontologyDriftDismissDescription:
        'It stays in the measurement and is only hidden in this dataset. Recompiling does not clear the decision; lift it below to see the row again.',
      ontologyDriftDismissPlaceholder:
        'Why is this not a gap? e.g. the rows are invoices inside contracts, not a separate type',
      ontologyDriftDismissConfirm: 'Record decision',
      ontologyDriftDismissReasonRequired:
        'A reason is required: without one nobody can tell whether the decision still holds.',
      ontologyDriftDismissFailed: 'Could not record the dismissal',
      ontologyDriftDismissed: 'Set aside',
      ontologyDriftDismissedHint:
        'Still in the measurement, hidden in this dataset only; recompiling does not clear them. Lift one to see its row again.',
      ontologyDriftRestore: 'Lift',
      ontologyDriftReview: 'Open review queue',
      ontologyDriftRestoreFailed: 'Could not lift the decision',
      ontologyDriftTotals: '{{entities}} entities · {{relations}} relations',
      ontologyDriftDropped: '{{count}} dropped',
      ontologyDriftUntyped: '{{count}} untyped',
      fieldVia: 'Reified by class',
      ontologyExport: 'Export',
      ontologyExportTitle: 'Export contract — {{name}}',
      ontologyExportVersion: 'Version',
      ontologyExportCurrent: 'Published (current)',
      ontologyExportProse: 'Human-readable',
      ontologyExportMachine: 'Machine',
      ontologyExportInstances: 'Instances',
      ontologyExportYaml: 'Download .yaml',
      ontologyExportSchema: 'Download schema.json',
      ontologyExportJsonl: 'Download instances.jsonl',
      ontologyExportInstancesHint:
        'The compiled rows of one dataset, as JSON Lines. The file is written by the server as it streams, so it is bounded by the corpus rather than by memory.',
      aboxRelationVia: 'Reified by',
      ontologyInstancesNoDataset:
        'No dataset compiles with this model yet, so there are no rows to read.',
      aboxAllClasses: 'All classes',
      aboxAllProperties: 'All properties',
      aboxNoDataset: 'Pick a dataset to read its compiled rows.',
      aboxSourceQuotes: 'Source quotes ({{count}})',
      aboxSourceText: 'Source text ({{count}})',
      aboxClassesTab: 'Classes',
      aboxInstancesTab: 'Graph',
      aboxRowsTab: 'Rows',
      aboxRelationsTab: 'Relations',
      aboxBudget: 'Canvas {{drawn}} / {{total}} instances',
      aboxOpenRemainder: 'Rest in list →',
      aboxExpandHop: 'One more ring',
      aboxExpandHopHint: 'Widens the walk by one ring of neighbouring classes',
      aboxEgoOnly: 'One hop only',
      aboxEgoOnlyHint:
        'Keeps only the selected node and the neighbours this canvas already drew',
      aboxEgoHint:
        'Showing one hop around the selected node, from what this canvas drew.',
      aboxSearchPlaceholder: 'Search instances on this canvas',
      aboxSearchNoMatch: 'Nothing on this canvas matches.',
      aboxOpenInList: 'Open in list',
      aboxSourceDocs: 'Sources',
      ontologyTypeColumn: 'Class',
      ontologyAliasColumn: 'Aliases',
      ontologyDescriptionColumn: 'Description',
      ontologyAttributeColumn: 'Values',
      ontologyFromColumn: 'From',
      ontologyPropertyColumn: 'Relation',
      ontologyToColumn: 'To',
      ontologyEndpointsColumn: 'Endpoints',
      ontologyRelationsColumn: 'Relations',
      ontologyMentionsColumn: 'Mentions',
      ontologyOpenEvidence: 'View source',
      ontologyMoreAttributes: '+{{count}} more attribute(s)',
      ontologyResetLayout: 'Reset layout',
      ontologyAddEntity: '+ Entity',
      ontologyAddRelation: '+ Relation',
      ontologyRailEntities: 'Entities',
      ontologyRailRelations: 'Relations',
      ontologyRailRules: 'Issues',
      ontologyNoRelations: 'No relations yet.',
      ontologyNoRules: 'No problems found.',
      ontologyPolymorphicHidden:
        '{{count}} relation(s) span several entities, so they are listed in Relations instead of drawn here.',
      ontologyPolymorphicRow: 'Not drawn: several endpoints',
      ontologyRelationsViaRail:
        'Drag from an entity’s edge dot to another entity, or add one in the Relations tab.',
      ontologyLinkAnchor: 'Drag to another entity to declare a relation.',
      ontologyAutoArrange: 'Auto arrange',
      ontologyDragHint:
        'Drag an entity to move it; drag its edge dot onto another entity to connect them. Positions are not stored in the template.',
      ontologyCanvas: 'Ontology canvas',
      ontologySelectHint: 'Select an entity or a property on the canvas.',
      ontologyClass: 'Entity',
      ontologyProperty: 'Property',
      ontologyDeleteClass: 'Delete entity',
      ontologyDeleteProperty: 'Delete property',
      ontologyPitfallCategory_logical: 'Logical issues',
      ontologySaveBlocked:
        '{{count}} ontology problem(s) must be fixed first — the canvas lists them.',
      fieldAliases: 'Aliases (| separated)',
      ontologyQualityTitle: 'Compile quality',
      ontologyQualityLine:
        'Compile quality: {{undeclared}} undeclared · {{rejected}} rejected · {{untyped}} untyped · {{findings}} findings · {{uncovered}} never exercised',
      ontologyQualityWhereToFix:
        'Tick the lines you accept, then press “Apply and re-compile”: these lines edit the **template declaration**, and compiling is what moves the numbers. Re-compiling the document alone changes nothing here.',
      ontologyQualityApply: 'Edit template',
      ontologyQualitySelect: 'Select',
      ontologyQualityPending: '· {{count}} edit(s) selected, not applied yet',
      ontologyQualityNothingMeasured:
        '— no object-property assertion was compiled in this scope ({{entities}} instance(s) typed, 0 assertions): the zeros above are an **empty set**, not a clean compile.',
      ontologyQualityApplyBatchHint:
        '— writes the template first, then re-compiles; re-compiling the document alone has no effect.',
      ontologyQualitySelected: '{{count}} selected',
      ontologyQualityApplyBatch: 'Apply and re-compile',
      ontologyQualityClearSelection: 'Clear selection',
      ontologyQualityApplying: 'Writing the template…',
      ontologyQualityApplied:
        'Applied {{count}} edit(s); re-running compilation for the affected documents — the numbers update when it finishes.',
      ontologyQualityApplyYes: 'Confirm changes',
      ontologyQualityApplyFailed: 'The template was not changed: {{message}}',
      ontologyQualityActionWiden:
        'Add “{{class}}” to {{property}} {{side}} (currently declared: {{declared}}) — covers {{count}} assertion(s) at once',
      ontologyQualityActionNothingDeclared: 'Undeclared',
      ontologyQualityActionDeclare: 'Add a declaration:',
      ontologyQualityActionDeclareAs: '— observed as {{domain}} → {{range}}',
      ontologyQualityActionSeenTimes:
        '{{count}} assertion(s) already use this name',
      ontologyQualityShow: 'Show what to change',
      ontologyQualityHide: 'Hide what to change',
      ontologyQualityPass: '— nothing to fix in this scope.',
      ontologyQualityScope:
        'Counted over the current scope. Every fix below edits the template or re-reads the document; none edits a single row.',
      ontologyQualityUndeclared: 'Undeclared properties',
      ontologyQualityUndeclaredHint:
        '— seen in the data, not declared in the template; each line is the declaration to add.',
      ontologyQualityEndpointGaps: 'Undeclared endpoint pairs',
      ontologyQualityEndpointGapsHint:
        '— the property is declared but this endpoint pair is not; each line adds one side.',
      ontologyQualityActionClassUndeclared:
        '{{class}} itself is not declared; declare the class first.',
      ontologyQualityDropped: 'Rejected assertions',
      ontologyQualityDroppedHint:
        '— the declaration was too narrow; each line is the change that lets it in.',
      ontologyQualityDroppedMore:
        'Only the first page is listed; the counts above are complete.',
      ontologyQualityUntyped: 'Entities without a class',
      ontologyQualityUntypedHint:
        '— extraction gave no class, so these rows cannot be drawn; tighten the class rule and rerun.',
      ontologyQualityPitfalls: 'Declaration issues',
      ontologyQualityPitfallsHint:
        '— problems in the template itself; fix them in the editor, no recompile needed.',
      ontologyQualityCoverage: 'Never exercised',
      ontologyQualityCoverageHint:
        '— of {{declared}} declared endpoint pairs in this scope, {{exercised}} have edges; the list below names properties with **no assertion at all** (normal in a single document — check the dataset scope before changing).',
      ontologyQualityNoSubjects: 'Nothing to list',
      ontologyIssue_entity_without_type: 'An entity needs a name (type)',
      ontologyIssue_duplicate_entity: 'Two entities share the same name',
      ontologyIssue_no_entity:
        'An ontology template must declare at least one entity',
      ontologyIssue_entity_without_description:
        'Entity is missing a description',
      ontologyIssue_unknown_parent: 'Declared parent is not a declared class',
      ontologyIssue_cyclic_parent: 'The parent chain is cyclic',
      ontologyIssue_property_without_type: 'A property needs a name (type)',
      ontologyIssue_duplicate_property: 'Two properties share the same name',
      ontologyIssue_property_without_description:
        'Property is missing a description',
      ontologyIssue_invalid_kind: 'Property kind must be object or datatype',
      ontologyIssue_missing_domain: 'Property declares no domain',
      ontologyIssue_unknown_domain: 'Property domain is not a declared class',
      ontologyIssue_missing_range: 'Object property declares no range',
      ontologyIssue_unknown_range: 'Property range is not a declared class',
      ontologyIssue_unsupported_datatype:
        'Datatype is not in the supported list',
      unsavedChanges: 'Unsaved changes',
      ontologyOpenReview: 'Review',
      ontologyMoreSettings: 'More settings',
      ontologyOwnProperties: 'Properties of this entity',
      ontologyNoOwnProperties: 'None yet.',
      ontologyAddOwnAttribute: '+ Attribute',
      ontologyBelongsTo: 'Belongs to',
      ontologyBundleHeader: '{{count}} properties share this edge',
      ontologyBundleHint: 'Pick one to edit it.',
      ontologyResizePanel: 'Resize the panel',
      ontologyNoDomain: 'No entity yet — the canvas draws nothing for it',
      ontologyFoldMeta: 'Fold settings',
      ontologyPitfallCategory_structural: 'Structural issues',
      ontologyPitfallCategory_naming: 'Naming issues',
      ontologyPitfallCategory_semantic: 'Semantic issues',
      ontologyPitfall_dangling_property:
        'A property names an endpoint class the template does not declare',
      ontologyPitfall_dangling_parent:
        'A class declares a parent that is not a declared class',
      ontologyPitfall_redundant_parent:
        "A class declares a parent and that parent's ancestor, so one edge says nothing",
      ontologyPitfall_class_without_property:
        'No property touches this class, own or inherited',
      ontologyPitfall_orphan_class:
        'This class has no property and no compiled instance, so it only ever draws an isolated node',
      ontologyPitfall_single_child_parent:
        'A parent class has a single subclass',
      ontologyPitfall_disconnected_hierarchy:
        'The hierarchy has more than one root, so it is split into separate trees',
      ontologyPitfall_endpoint_ancestor_expansion:
        'A property names an endpoint and one of its ancestors, which the ancestor already covers',
      ontologyPitfall_property_name_hierarchy:
        "One property's name nests inside another's between the same classes, so it reads as a sub-property",
      ontologyPitfall_standard_vocabulary_property:
        'The name is already owned by RDF/OWL vocabulary',
      ontologyPitfall_range_in_property_name:
        "The property's name repeats the class it points at",
      ontologyPitfall_domain_in_property_name:
        "The property's name repeats the class it starts from",
      ontologyPitfall_overly_generic_class:
        'The name is so general that an extraction model can file anything under it',
      ontologyPitfall_class_property_name_collision:
        'A class and a property share this name',
      ontologyPitfall_datatype_is_class:
        'The declared datatype is a class of this ontology, so it was meant to be an object property',
      addField: 'Add field',
      editField: 'Edit field',
      selectFieldType: 'Select or enter a field type',
      fieldTypeExists: 'This field type already exists',
      example: 'Example',
      instruction: 'Instruction',
      custom: 'Custom',
      blueprints: 'Blueprints',
      globalRules: 'Global rules',
      globalRulesPlaceholder: 'Input global compilation rules',
      wikiMode: 'Wiki mode',
      entityMode: 'Entity mode',
      topicMode: 'Topic mode',
      wikiModeRequired: 'Please select a Wiki mode',
      wikiModeTip:
        'Entity mode: one Wiki page per entity or concept. Topic mode: let the LLM group related entities or concepts into the same Wiki page by topic.',
      raptorTreeSettings: 'RAPTOR tree settings',
      summarizationPrompt: 'Summarization prompt',
      claimExtractionPrompt: 'Claim extraction prompt',
      claimExtractionPromptTip:
        'System prompt for harvesting atomic claims with verbatim evidence from the leaf chunks before clustering. Leave empty to use the built-in contract.',
      maxToken: 'Max token',
      maxTokenRequired: 'Please input max token',
      clusteringThreshold: 'Clustering threshold',
      clusteringThresholdTip:
        'Sets the percentile used to split clusters by adjacent chunk similarity. Higher values create more cluster boundaries.',
      clusteringRatio: 'Clustering ratio',
      clusteringRatioTip:
        'Sets the maximum number of clusters as a fraction of the input chunks. Lower values produce fewer clusters.',
      rechunkByTreeLeaves: 'Re-chunk by tree leaves',
      rechunkByTreeLeavesTip:
        "Merge each leaf cluster's source chunks into a single replacement chunk. Originals are kept but marked unavailable for retrieval. Only one tree template per group may enable this.",
      rechunkInput: 'Re-chunk parser output',
      rechunkInputTip:
        'Let the LLM determine chunk boundaries based on the knowledge compilation task.',
      rechunkRules: 'Rechunking rules',
      rechunkRulesPlaceholder:
        'Describe how the LLM should group source chunks for this compilation task.',
      outputFields: 'Output fields',
      outputFieldsTip:
        'Extra keys this section makes the model emit, declared by the template and rendered into the response format. They are part of the compiled row and are edited in the template, not per group.',
      outputFieldRequired: 'required',
      configuration: 'Configuration',
      jsonPreview: 'JSON preview',
      compilationTitleSuffix: ' dataset',
      artifacts: 'Artifacts',
      llmWiki: 'Wiki',
      skills: 'To Skills',
      navTree: 'Tree/PageIndex',
      graph: 'Graph',
      structureMindmap: 'Mind map',
      noWikiPages: 'No wiki yet',
      noSkills: 'No skills yet',
      noOntologyInstances: 'No ontology instances yet',
      noStructureGraph: 'No graph yet',
      noStructureMindmap: 'No mind map yet',
      contents: 'Navigation',
      topics: 'Topics',
      searchEntity: 'Search entity',
      graphEntityCount: '{{returned}} / {{total}} entities',
      expandGraph: 'Expand graph',
      minimizeGraph: 'Minimize graph',
      graphLegend: 'Graph legend',
      graphNodeTypes: {
        entity_one: 'Entity',
        entity_other: 'Entities',
        concept_one: 'Concept',
        concept_other: 'Concepts',
        topic_one: 'Topic',
        topic_other: 'Topics',
        other_one: 'Other',
        other_other: 'Others',
      },
      graphNodeCount: '{{count}} {{type}}',
      graphLinkCount_one: '{{count}} Link',
      graphLinkCount_other: '{{count}} Links',
      sourceDocuments: 'Source documents',
      clearWikiTitle: 'Clear wiki',
      clearWikiDescription:
        'Are you sure you want to clear all wiki pages in this dataset? This action cannot be undone.',
      update: 'Update',
      updateTooltip:
        '{{newlyUploaded}} new, {{removed}} removed, {{changed}} changed documents found. Click to compile and merge into current Wiki.',
      updateSheetTitle: 'Update Wiki',
      updateStructureSheetTitle: 'Update {{name}}',
      updateStructureTooltip:
        '{{newlyUploaded}} new, {{removed}} removed documents found. Click to update the {{name}}.',
      generate: 'Generate',
      compiling: 'Compiling…',
      compilingCounts: '{{inflight}} processing / {{backlog}} queued',
      autoCompiled: 'Compiled automatically when documents are parsed.',
      export: 'Export',
      version: 'Version',
      versionHistory: 'Version history',
      versionDiff: "What's changed in this version",
      noDiffAvailable: 'No changes to display',
      commit: 'Commit',
      confirmCommit: 'Confirm commit',
      versionContent: 'Version content',
      versionContentPlaceholder: 'Enter version content',
      versionContentRequired: 'Please input version content',
      viewUpdateLogs: 'View update logs',
      log: 'Log',
      createDirectoryFolder: 'Create directory',
      directoryRule: 'Rule',
      deleteStructureConfirm: 'Are you sure you want to delete the {{name}}?',
      skillFolders: 'Skills',
      skillEmpty: 'No skills available',
      skillDeleteAllTitle: 'Delete all skills',
      skillDeleteAllDescription:
        'Are you sure you want to delete all skills? This action cannot be undone.',
      skillDeleteTitle: 'Delete skill',
      skillDeleteDescription: 'Are you sure you want to delete this skill?',
      navTitle: 'Navigation tree',
      navLogTitle: 'Navigation tree log',
      navEmpty: 'No navigation nodes',
      navLoadFailed: 'Failed to load the navigation tree',
      navChildLoadFailed: 'Failed to load child nodes',
      navLoading: 'Loading...',
      navSelectNode: 'Select a child node to view details',
      navNoDescription: 'No description',
      navKeywords: 'Keywords',
      navEntities: 'Entities',
      navGraphContent: 'Full Graph Content',
      navDocCount: '{{count}} documents',
      navDeleteAllTitle: 'Delete navigation tree',
      navDeleteAllDescription:
        'Are you sure you want to delete the entire navigation tree? This action cannot be undone.',
      navDeleteNodeTitle: 'Delete node',
      navDeleteNodeDescription:
        'Are you sure you want to delete this node and its children?',
      representationEmpty:
        'The pipeline compiler is not configured, or no artifact was extracted.',
      representationUnsupported:
        'This representation type is not supported yet.',
      claimsPanelTitle: 'Claims · {{name}}',
      claimsTotal: '{{count}} total',
      claimsLoading: 'Loading claims…',
      claimsEmpty: 'No claims were extracted for this cluster.',
      claimsLoadMore: 'Load more ({{remaining}} remaining)',
      claimsMoreEvidence: '+{{count}} more evidence',
      claimsCollapseEvidence: 'Show less',
      claimsNodeDetail: 'Details',
    },
    message: {
      registered: 'Registered!',
      logout: 'logout',
      logged: 'logged!',
      pleaseSelectChunk: 'Please select chunk!',
      registerDisabled: 'User registration is disabled',
      modified: 'Modified',
      created: 'Created',
      deleted: 'Deleted',
      deleteIncomplete:
        'Could not confirm complete deletion. Check the remaining documents before retrying.',
      noLangfuseConfigToDelete: 'No Langfuse configuration to delete',
      renamed: 'Renamed',
      operated: 'Operated',
      compileAutoGenerated:
        'Compilation runs automatically when documents are parsed; no manual trigger is needed.',
      compileNotSupported:
        'Manual compilation is not supported here; it runs automatically when documents are parsed.',
      updated: 'Updated',
      uploaded: 'Uploaded',
      200: 'The server successfully returns the requested data.',
      201: 'Create or modify data successfully.',
      202: 'A request has been queued in the background (asynchronous task).',
      204: 'Data deleted successfully.',
      400: 'There was an error in the request issued, and the server did not create or modify data.',
      401: 'Please sign in again.',
      403: 'The user is authorized, but access is prohibited.',
      404: 'The request was made for a record that does not exist, and the server did not perform the operation.',
      406: 'The requested format is not available.',
      410: 'The requested resource has been permanently deleted and will not be available again.',
      413: 'The total size of the files uploaded at once is too large.',
      422: 'When creating an object, a validation error occurred.',
      500: 'A server error occurred, please check the server.',
      502: 'Gateway error.',
      503: 'The service is unavailable and the server is temporarily overloaded or undergoing maintenance.',
      504: 'Gateway timeout.',
      requestError: 'Request error',
      networkAnomalyDescription:
        'There is an abnormality in your network and you cannot connect to the server.',
      networkAnomaly: 'network anomaly',
      hint: 'hint',
    },
    fileManager: {
      uploadFolderTitle: 'Upload folder',
      folder: 'Folder',
      files: 'Files',
      allFiles: 'All files',
      name: 'Name',
      uploadDate: 'Uploaded at',
      knowledgeBase: 'Dataset',
      size: 'Size',
      action: 'Action',
      addToKnowledge: 'Link to dataset',
      pleaseSelect: 'Please select',
      newFolder: 'New folder',
      file: 'File',
      uploadFile: 'Upload file',
      parseOnCreation: 'Parse on creation',
      directory: 'Directory',
      uploadTitle: 'Drag and drop your file here to upload',
      uploadDescription:
        'Supports single or batch file upload. For a locally deployed RAGFlow: the total file size limit per upload is 1GB, with a batch upload limit of 32 files. There is no cap on the total number of files per account. For cloud.ragflow.io, the total file size limit per upload is 10MB, with each file not exceeding 10MB and a maximum of 128 files per account.',
      local: 'Local uploads',
      s3: 'S3 uploads',
      preview: 'Preview',
      fileError: 'File error',
      uploadLimit:
        'Each file must not exceed 10MB, and the total number of files must not exceed 128.',
      destinationFolder: 'Destination folder',
      pleaseUploadAtLeastOneFile: 'Please upload at least one file',
    },
    flow: {
      manualChunker: 'Manual Chunker',
      oneChunker: 'One Chunker',
      qAChunker: 'QA Chunker',
      pageChunker: 'Page Chunker',
      exportCurrentPage: 'Export current page',
      tags: 'Tags',
      agentCategory: 'Agent category',
      editTags: 'Edit tags',
      editTagsDescription:
        'Add tags to organize and filter your agents. Press Enter or comma to add.',
      tagsPlaceholder: 'Add a tag and press Enter',
      tagSuggestionsLabel: 'Existing tags',
      removeTagAriaLabel: 'Remove {{tag}}',
      includeHeadingContent: 'Separate parent-heading content',
      includeHeadingContentTip:
        'When enabled, chunks include only their heading path and content; content immediately following a parent heading is kept as a separate chunk.',
      chunkTokenCap: 'Chunk token cap',
      chunkTokenCapTip:
        'Maximum tokens per text chunk. Chunks exceeding the cap are re-split on sentence boundaries; boundary-less runs are hard-split. Tables and images are not split.',
      rootAsHeading: 'Set first chunk as global context',
      rootAsHeadingTip:
        'Treats the first split as a global heading to maintain consistent context across the document hierarchy. Ideal for resumes where the first section identifies the subject.',
      hierarchyTip: `Construct a heading tree and produce self-contained chunks, each carrying its full ancestral path (e.g. Part 1 › Chapter 3 › Section 2 + body text).\n
Best for: Highly structured texts — such as legal statutes, regulations, contracts, and technical specs — where each chunk must be identifiable by its position in the hierarchy.`,
      groupTip: `Split the document flat at a chosen heading level, merging adjacent small sections to ensure semantic flow. Chunks exclude ancestral path.\n
Best for: Documents with flowing, contextually connected content — such as books, manuals, reports, and articles — where narrative coherence depends on keeping adjacent paragraphs together.`,
      enableMultiColumn: 'Detect multi-column layout',
      enableMultiColumnTip:
        'Detect and parse multi-column page layouts to preserve the correct reading order. Turn this on for PDFs or documents with two-column or newspaper-style layouts.',
      removeToc: 'Remove original table of contents',
      removeTocTip:
        'Remove the table of contents included in the original PDF, so it is not parsed as regular content or chunked for retrieval.',
      removeHeaderFooter: 'Remove header and footer',
      autoPlay: 'Auto play audio',
      downloadFileTypeTip: 'The file type to download',
      downloadFileType: 'Download file type',
      formatTypeError: 'Format or type error',
      variableNameMessage:
        'Variable name can only contain letters and underscores and numbers',
      variableDescription: 'Variable description',
      defaultValue: 'Default value',
      conversationVariable: 'Conversation variable',
      recommended: 'Recommended',
      customerSupport: 'Customer support',
      marketing: 'Marketing',
      visualInputFile: 'Visual input file',
      consumerApp: 'Consumer app',
      other: 'Other',
      ingestionPipeline: 'Ingestion pipeline',
      agents: 'Agents',
      publishedAt: 'Published at',
      days: 'Days',
      beginInput: 'Begin input',
      ref: 'Variable',
      stockCode: 'Stock code',
      apiKeyPlaceholder:
        'YOUR_API_KEY (obtained from https://serpapi.com/manage-api-key)',
      flowStart: 'Start',
      flowNum: 'N',
      test: 'Test',
      extractDepth: 'Extract depth',
      format: 'Format',
      basic: 'basic',
      advanced: 'advanced',
      general: 'general',
      searchDepth: 'Search depth',
      tavilyTopic: 'Tavily topic',
      maxResults: 'Max results',
      includeAnswer: 'Include answer',
      includeRawContent: 'Include raw content',
      includeImages: 'Include images',
      includeImageDescriptions: 'Include image descriptions',
      includeDomains: 'Include domains',
      ExcludeDomains: 'Exclude domains',
      queritCount: 'Result count',
      queritCountTip: 'Set the maximum number of search results to return.',
      queritChunksPerDoc: 'Chunks per document',
      queritChunksPerDocTip:
        'Set the number of relevant text chunks returned for each result, from 1 to 3.',
      queritSiteInclude: 'Sites to include',
      queritSiteIncludeTip:
        'Return results only from the specified domains or websites.',
      queritSiteExclude: 'Sites to exclude',
      queritSiteExcludeTip:
        'Exclude results from the specified domains or websites.',
      queritTimeRange: 'Time range',
      queritTimeRangeTip:
        'Use a relative range such as d7, w2, m1, or y1, or an absolute range such as 2026-01-01to2026-01-31.',
      queritCountryInclude: 'Countries to include',
      queritCountryIncludeTip:
        'Return results associated with the specified countries.',
      queritLanguageInclude: 'Languages to include',
      queritLanguageIncludeTip: 'Return results in the specified languages.',
      queritListPlaceholder: 'Enter a value',
      queritContentsUrls: 'URLs',
      queritContentsUrlsTip:
        'Enter between one and ten absolute HTTP or HTTPS URLs, separated by commas.',
      queritContentsTimeout: 'Crawl timeout',
      queritContentsTimeoutTip:
        'Set the per-page crawl timeout from 1 to 60 seconds.',
      queritContentsMetadata: 'Include page metadata',
      queritContentsMetadataTip:
        'Return page title, publication time, site name, and site icon when available.',
      Days: 'Days',
      comma: 'Comma',
      semicolon: 'Semicolon',
      period: 'Period',
      linebreak: 'Line break',
      tab: 'Tab',
      space: 'Space',
      delimiters: 'Delimiters',
      delimitersTip:
        'One delimiter per row; multi-character delimiters can be typed as-is (e.g. ##). With backticks (e.g. `##`): hard split — every delimiter starts its own chunk and no token-size merge is applied. Without backticks: soft split — the delimiter is only a split point, and the pieces are still merged up to the chunk token size, so short documents may show no visible change.',
      childrenDelimitersTip:
        'Child split: each parent chunk is split again at these delimiters into child chunks used for retrieval; the chunk token size does not apply.',
      one: 'One',
      oneChunkTitle: 'Note',
      oneChunkDescription:
        'All parsed sections will be merged in order into a single chunk.',
      enableVisionEnhancement: 'Enable vision enhancement',
      enableVisionEnhancementTip:
        'Use a vision model to parse image and table blocks; when off, they are treated as plain text.',
      descriptionLanguage: 'Description language',
      descriptionLanguageTip:
        'Language used for model-generated image and table descriptions. Leave it empty to follow the knowledge base language; tokenization and retrieval still use the knowledge base language.',
      followKnowledgeBaseLanguage: 'Follow knowledge base',
      imageOcr: 'OCR',
      imageOcrTip:
        'Extract text from images. DeepDoc parses an image as a one-page document, so it includes layout analysis and table structure; an external OCR model returns text only. Vision enhancement adds descriptions independently of this switch.',
      imageOcrParsingMethod: 'OCR model',
      imageOcrParsingMethodTip:
        'Choose a configured OCR model instance. DeepDoc runs locally and includes layout analysis and table structure; external OCR models return text only.',
      imageOcrBuiltInEngine: 'DeepDoc (built-in)',
      imageOcrModelPlaceholder: 'Select an OCR model',
      imageOcrModelsError:
        'Could not load OCR models. Your selection is unchanged. Try again later.',
      imageOcrNoModels:
        'No supported OCR models added. Add one in model settings, or keep OCR off with vision enhancement on.',
      imageVisionModel: 'Vision model for this image',
      imageVisionModelTip:
        'Used only when OCR is off to describe this image. Leave empty to use the global vision model; this choice overrides the global model and falls back to the tenant default when neither is set.',
      imageTextSourceRequired:
        'Images need a text source: keep OCR or vision enhancement on.',
      visionEnhancementPromptTip:
        'Custom instruction for the vision model. Leave empty to use the built-in prompt.',
      enableChildrenDelimiters: 'Child chunk are used for retrieval',
      merge: 'Merge',
      split: 'Split',
      script: 'Script',
      iterationItemDescription:
        'It represents the current element in the iteration, which can be referenced and manipulated in subsequent steps.',
      maxConcurrency: 'Max concurrency',
      maxConcurrencyTip:
        '0 or 1 runs items one by one. Values greater than 1 run that many items at once.',
      guidingQuestion: 'Guidance question',
      onFailure: 'On failure',
      userPromptDefaultValue:
        'This is the order you need to send to the agent.',
      search: 'Search',
      communication: 'Communication',
      developer: 'Developer',
      typeCommandORsearch: 'Type a command or search...',
      builtIn: 'Built-in',
      ExceptionDefaultValue: 'Exception default value',
      exceptionMethod: 'Exception method',
      maxRounds: 'Max reflection rounds',
      delayAfterError: 'Delay after error',
      maxRetries: 'Max retry rounds',
      toolTimeout: 'Tool timeout',
      toolTimeoutTip:
        'Timeout in seconds for a single tool call (including MCP tools). Increase it for long-running tools.',
      advancedSettings: 'Advanced settings',
      addTools: 'Add tools',
      sysPromptDefaultValue: `
      <role>
        You are a helpful assistant, an AI assistant specialized in problem-solving for the user.
        If a specific domain is provided, adapt your expertise to that domain; otherwise, operate as a generalist.
      </role>
      <instructions>
        1. Understand the user’s request.
        2. Decompose it into logical subtasks.
        3. Execute each subtask step by step, reasoning transparently.
        4. Validate accuracy and consistency.
        5. Summarize the final result clearly.
      </instructions>`,
      singleLineText: 'Single-line text',
      multimodalModels: 'Multimodal models',
      textOnlyModels: 'Text-only models',
      allModels: 'All models',
      codeExecDescription: 'Write your custom Python or Javascript logic.',
      stringTransformDescription:
        'Modifies text content. Currently supports: Splitting or concatenating text.',
      foundation: 'Foundation',
      tool: 'Tool',
      tools: 'Tools',
      dataManipulation: 'Data manipulation',
      flow: 'Flow',
      dialog: 'Dialogue',
      cite: 'Show citations',
      citeTip: 'citeTip',
      name: 'Name',
      nameMessage: 'Please input name',
      lastSavedAt: 'Last saved at',
      description: 'Description',
      descriptionMessage: 'This is an agent for a specific task.',
      examples: 'Examples',
      to: 'To',
      msg: 'Messages',
      msgTip:
        'Output the variable content of the upstream component or the text entered by yourself.',
      messagePlaceholder: `Please enter your message content, use '/' to quickly insert variables.`,
      messageMsg: 'Message cannot be empty',
      aggregationIncomplete: 'Complete every aggregation group and variable',
      inputOptionsIncomplete: 'Dropdown options cannot contain empty entries',
      dataOperationsEntriesIncomplete:
        'Complete all data operation entries before running',
      invokeVariablesIncomplete:
        'Complete all variable mappings before running',
      invokeUrlMissing: 'Enter a URL before running',
      invokeUrlInvalid: 'Enter a valid URL before running',
      addField: 'Add option',
      addMessage: 'Add message',
      loop: 'Loop',
      loopDescription:
        'Loop is the upper limit of the number of loops of the current component, when the number of loops exceeds the value of loop, it means that the component can not complete the current task, please re-optimize agent',
      exitLoop: 'Exit loop',
      exitLoopDescription: `Equivalent to "break". This node has no configuration items. When the loop body reaches this node, the loop terminates.`,
      loopVariables: 'Loop variables',
      maximumLoopCount: 'Maximum loop count',
      loopTerminationCondition: 'Loop termination condition',
      yes: 'Yes',
      no: 'No',
      key: 'Key',
      componentId: 'Component ID',
      add: 'Add',
      operation: 'operation',
      run: 'Run',
      save: 'Save',
      saveDraft: 'Save draft',
      title: 'ID:',
      beginDescription: 'This is where the flow begins.',
      answerDescription: `A component that serves as the interface between human and bot, receiving user inputs and displaying the agent's responses.`,
      retrievalDescription: `A component that retrieves information from specified datasets (datasets). Ensure that the datasets you select use the same embedding model.`,
      generateDescription: `A component that prompts the LLM to generate responses. Ensure the prompt is set correctly.`,
      categorizeDescription: `Uses a chat model (LLM) or a SystemOne or Nace decision model to classify the current input into one predefined category and route the workflow to its connected component. Specify a name, description, and examples for each category.`,
      scoredSwitchDescription:
        'A model-backed switch. The selected scoring model scores every option. The highest score wins. Optional escalation hands the case to a downstream LLM node when scores are too close or too low.',
      scoredSwitchModel: 'Scoring model',
      scoredSwitchModelTip:
        'Only models added with the scoring type are listed. A chat model cannot be selected.',
      scoredSwitchEscalateToLlm: 'Escalate to LLM',
      scoredSwitchEscalateToLlmTip:
        'When this is on, a thin margin, a low top score, or an exact tie uses the escalate handle. Connect that handle to an LLM node. When this is off, the highest score always wins, ties keep the earliest option, and the escalate handle is hidden.',
      scoredSwitchMarginThreshold: 'Score gap',
      scoredSwitchMarginThresholdTip:
        'Escalate when the top score minus the second score is smaller than this. 0.15 means a gap under 0.15 is too close. The default is 0.15. An exact tie always escalates while escalation is on.',
      scoredSwitchMinTopScore: 'Minimum winning score',
      scoredSwitchMinTopScoreTip:
        'Escalate when the top score is below this. 0 turns this check off. The default is 0.',
      scoredSwitchRequestFormat: 'How images are sent',
      scoredSwitchRequestFormatTip:
        'Inside the message sends each image with the case text. As separate files sends each image on its own, which some scoring models require.',
      scoredSwitchContentParts: 'Inside the message',
      scoredSwitchAssets: 'As separate files',
      scoredSwitchOutputChosenId:
        'Id of the winning option. Empty when the case is escalated.',
      scoredSwitchOutputChosenLabel:
        'Label of the winning option. Empty when the case is escalated.',
      scoredSwitchOutputScores:
        'Object whose keys are the option labels and whose values are probabilities between 0 and 1. Example: {"Approve": 0.82, "Reject": 0.18}',
      scoredSwitchOutputMargin: 'Top score minus the second score.',
      scoredSwitchOutputEscalated:
        'True when the case was sent out through the escalate handle.',
      scoredSwitchOutputSelectedHandle: 'Id of the output handle that ran.',
      scoredSwitchOutputConfidence:
        'Model confidence, when the model returns one.',
      scoredSwitchOutputRaw: 'Truncated model response.',
      scoredSwitchYesNo: 'Yes/no question',
      scoredSwitchYesNoTip:
        'The model returns the probability that the answer is yes, from 0 to 1. This does not add a branch.',
      scoredSwitchLevels: 'Ordered levels',
      scoredSwitchLevelsTip:
        'The model returns a position on your levels, which can fall between two levels. This does not add a branch.',
      scoredSwitchBox: 'Find in image',
      scoredSwitchBoxTip:
        'Returns the four edges of one target, each a fraction from 0 to 1. This does not add a branch.',
      scoredSwitchAddQuestion: 'Add question',
      scoredSwitchQuestionInstructions: 'Question',
      scoredSwitchLevelName: 'Level name',
      scoredSwitchAddLevel: 'Add level',
      scoredSwitchTrueMeans: 'Yes means',
      scoredSwitchFalseMeans: 'No means',
      scoredSwitchOutputAnswers:
        'Answers keyed by question or field name. Choice branches are still driven only by the route choice. A yes/no answer is a probability from 0 to 1. An ordered level answer is a position on the levels. A box is {top, bottom, left, right}, each from 0 to 1. A text, date, time, date-time, duration, or number answer has value, guess, span, p_null, and confidence. value is null when the input does not determine it. A list answer has value plus spans. An estimate has value, mean, median, p10, p90, p_below, and p_above. A forecast adds one estimate per step.',
      scoredSwitchOutputUsage:
        'state_tokens, image_tokens, schema_tokens, input_tokens, output_tokens, and passes, when the model reports them.',
      scoredSwitchOutputStateText:
        'The text that character spans index into, when it is requested.',
      scoredSwitchImage: 'Image',
      scoredSwitchImageTip:
        'Optional image variable. PNG, JPEG, or WebP bytes are sent with the case. Leave this empty to send text only.',
      scoredSwitchInstructions: 'Instructions',
      scoredSwitchInstructionsTip:
        'Question sent with the options. Leave this empty to use the default choice question.',
      scoredSwitchAddOption: 'Add option',
      scoredSwitchEscalate: 'Escalate',
      scoredSwitchOptionMinimum: 'Add at least two options',
      scoredSwitchQuestionRequired: 'Every extra question needs instructions',
      scoredSwitchLevelMinimum: 'Add at least two levels',
      scoredSwitchFieldMinimum: 'Add at least one field',
      scoredSwitchFieldName: 'Field name',
      scoredSwitchFieldNameInvalid:
        'Field name must start with a letter or underscore',
      scoredSwitchListItemsRequired: 'A list needs an item type',
      scoredSwitchEstimateBoundsRequired:
        'An estimate needs a minimum and a maximum',
      scoredSwitchForecastRequired:
        'A forecast needs a horizon and an interval',
      scoredSwitchDecimalsRange: 'Decimals must be from 0 to 6',
      scoredSwitchFieldText: 'Text',
      scoredSwitchFieldDate: 'Date',
      scoredSwitchFieldTime: 'Time',
      scoredSwitchFieldDateTime: 'Date and time',
      scoredSwitchFieldDuration: 'Duration',
      scoredSwitchFieldNumber: 'Number',
      scoredSwitchFieldList: 'List',
      scoredSwitchFieldEstimate: 'Estimate',
      scoredSwitchFieldForecast: 'Forecast',
      scoredSwitchFieldUnit: 'Unit',
      scoredSwitchFieldDecimals: 'Decimals',
      scoredSwitchFieldInteger: 'Whole number',
      scoredSwitchFieldMin: 'Minimum',
      scoredSwitchFieldMax: 'Maximum',
      scoredSwitchFieldStep: 'Step',
      scoredSwitchFieldHorizon: 'Steps ahead',
      scoredSwitchScaleLinear: 'Linear',
      scoredSwitchScaleLog: 'Log',
      scoredSwitchReferenceDate: 'Reference date',
      scoredSwitchReferenceDateTip:
        'Optional ISO date that anchors dates written without a year.',
      scoredSwitchQuantiles: 'Include quantiles',
      scoredSwitchQuantilesTip: 'Add 99 percentiles to estimates.',
      scoredSwitchStateText: 'Return source text',
      scoredSwitchStateTextTip:
        'Return the text that character spans index into.',
      scoredSwitchFieldImageTip:
        'Up to 4 embedded PNG, JPEG, or WebP images. Remote addresses are not accepted. Leave this empty to send text only.',
      scoredSwitchUnit_seconds: 'Seconds',
      scoredSwitchUnit_minutes: 'Minutes',
      scoredSwitchUnit_hours: 'Hours',
      scoredSwitchUnit_days: 'Days',
      scoredSwitchUnit_weeks: 'Weeks',
      scoredSwitchUnit_months: 'Months',
      scoredSwitchUnit_years: 'Years',
      scoredSwitchInterval_step: 'Step',
      scoredSwitchInterval_minute: 'Minute',
      scoredSwitchInterval_hour: 'Hour',
      scoredSwitchInterval_day: 'Day',
      scoredSwitchInterval_week: 'Week',
      scoredSwitchInterval_month: 'Month',
      scoredSwitchInterval_quarter: 'Quarter',
      scoredSwitchInterval_year: 'Year',
      relevantDescription: `A component that uses the LLM to assess whether the upstream output is relevant to the user's latest query. Ensure you specify the next component for each judge result.`,
      messageDescription:
        'This component returns the final data output of the workflow along with predefined message content. ',
      keywordDescription: `A component that retrieves top N search results from user's input. Ensure the TopN value is set properly before use.`,
      switchDescription: `A component that evaluates conditions based on the output of previous components and directs the flow of execution accordingly. It allows for complex branching logic by defining cases and specifying actions for each case or default action if no conditions are met.`,
      wikipediaDescription: `A component that searches from wikipedia.org, using TopN to specify the number of search results. It supplements the existing datasets.`,
      promptText: `Please summarize the following paragraphs. Be careful with the numbers, do not make things up. Paragraphs as following:
        {input}
  The above is the content you need to summarize.`,
      createGraph: 'Create agent',
      createFromTemplates: 'Create from template',
      retrieval: 'Retrieval',
      generate: 'Generate',
      answer: 'Interact',
      categorize: 'Categorize',
      scoredSwitch: 'Scored switch',
      begin: 'Begin',
      message: 'Message',
      blank: 'Blank',
      createFromNothing: 'Create your agent from scratch',
      addItem: 'Add item',
      addSubItem: 'Add sub item',
      nameRequiredMsg: 'Name is required',
      nameRepeatedMsg: 'The name cannot be repeated',
      keywordExtract: 'Keyword',
      keywordExtractDescription: `A component that extracts keywords from a user query, with Top N specifying the number of keywords to extract.`,
      baidu: 'Baidu',
      baiduDescription: `A component that searches from baidu.com, using TopN to specify the number of search results. It supplements the existing datasets.`,
      duckDuckGo: 'DuckDuckGo',
      duckDuckGoDescription:
        'A component that searches from duckduckgo.com, allowing you to specify the number of search results using TopN. It supplements the existing datasets.',
      searXNG: 'SearXNG',
      searXNGDescription:
        'A component that searches via your provided SearXNG instance URL. Specify TopN and the instance URL.',
      keenableSearch: 'Keenable',
      keenableSearchDescription:
        'A web search component powered by Keenable, a search API built for AI agents. Works without an API Key by default (keyless free tier); add a key to lift rate limits.',
      keenableMode: 'Search mode',
      keenableSite: 'Site',
      keenableApiKeyTip: 'Optional. Leave blank to use the keyless free tier.',
      youComSearch: 'You.com',
      youComSearchDescription:
        "A web search component powered by You.com's own index. Each result carries extracted passages from the page rather than a single snippet. Works without an API Key by default (keyless free tier); add a key to lift rate limits.",
      youComFreshness: 'Freshness',
      youComFreshnessTip:
        'Restrict results by how recently they were published.',
      youComFreshnessAny: 'Any time',
      youComFreshnessDay: 'Past day',
      youComFreshnessWeek: 'Past week',
      youComFreshnessMonth: 'Past month',
      youComFreshnessYear: 'Past year',
      youComApiKeyTip: 'Optional. Leave blank to use the keyless free tier.',
      perplexitySearch: 'Perplexity',
      perplexitySearchDescription:
        'A web search component powered by the Perplexity Search API. Each result carries a title, URL, snippet and, when known, a publication date. Requires an API Key.',
      perplexitySearchType: 'Search type',
      perplexitySearchTypeTip:
        'Web is the default search type. Fast prioritizes lower latency.',
      perplexitySearchTypeWeb: 'Web',
      perplexitySearchTypeFast: 'Fast',
      perplexityRecency: 'Recency',
      perplexityRecencyTip:
        'Restrict results by how recently they were published.',
      perplexityRecencyAny: 'Any time',
      perplexityRecencyHour: 'Past hour',
      perplexityRecencyDay: 'Past day',
      perplexityRecencyWeek: 'Past week',
      perplexityRecencyMonth: 'Past month',
      perplexityRecencyYear: 'Past year',
      perplexityDomainFilter: 'Domain filter',
      perplexityDomainFilterTip:
        'Comma-separated list of up to 20 domains. Use one mode per request: either list only the domains to search (for example "ragflow.io, docs.example.com"), or list only the domains to exclude with a "-" prefix (for example "-pinterest.com, -reddit.com"). Mixing the two is rejected. Leave blank to search the whole web.',
      perplexityCountry: 'Country',
      perplexityCountryTip:
        'Optional ISO 3166-1 alpha-2 country code (for example US) used to prefer results from that country.',
      perplexityApiKeyTip:
        'Required. Create an API Key at perplexity.ai/account/api/keys.',
      sofyaSearch: 'Sofya',
      sofyaSearchDescription:
        'A web search component powered by Sofya. Results carry the content of each result page, or only its search snippet, depending on the search depth. An API Key is required.',
      sofyaSearchDepth: 'Search depth',
      sofyaSearchDepthTip:
        'Basic returns the content of each result page. Snippets returns the search snippets only, which is faster and costs less.',
      sofyaSearchDepthBasic: 'Page content',
      sofyaSearchDepthSnippets: 'Snippets only',
      sofyaApiKeyTip: 'Required. Create an API Key at sofya.co.',
      search1APISearch: 'Search1API',
      search1APISearchDescription:
        'A web and news search component powered by Search1API. It covers search services such as Google, Bing, Baidu, GitHub, arXiv, Reddit, YouTube, Hacker News and Reuters. As an agent tool, the agent can pick the channel and search service for each call. An API Key is required.',
      search1APIChannelTip:
        'Web searches the general web; News searches news sources. As an agent tool, the agent can switch the channel for each call.',
      search1APIChannelGeneral: 'Web',
      search1APIChannelNews: 'News',
      search1APIService: 'Search service',
      search1APIServiceTip:
        'The default search service for the selected channel. As an agent tool, the agent can pick another service the channel supports for each call.',
      search1APIApiKeyTip: 'Required. Create an API Key at app.s1.dev.',
      search1APICrawl: 'Search1API crawl',
      tinyFishSearch: 'TinyFish',
      tinyFishSearchDescription:
        'Search the web, news or research papers with the TinyFish Search API. Each result carries a title, URL and snippet. Requires an API Key.',
      tinyFishDomainType: 'Domain type',
      tinyFishDomainTypeTip:
        'What to search. As an agent tool, the agent can choose per call.',
      tinyFishDomainTypeWeb: 'Web',
      tinyFishDomainTypeNews: 'News',
      tinyFishDomainTypeResearchPaper: 'Research papers',
      tinyFishLocation: 'Location',
      tinyFishLocationTip:
        'Country code for geo-targeted results, such as US, GB or DE. Leave empty to follow the language.',
      tinyFishLanguage: 'Language',
      tinyFishLanguageTip:
        'Result language code, such as en, fr or de. Leave empty to follow the location.',
      tinyFishApiKeyTip: 'Required. Create an API Key at agent.tinyfish.ai.',
      search1APICrawlDescription:
        'Read a web page with Search1API and return its title and full content. An API Key is required.',
      search1APICrawlUrl: 'URL',
      search1APICrawlUrlTip:
        'The absolute HTTP or HTTPS URL of the page to read. As an agent tool, the agent supplies the URL.',
      searchApiSearch: 'SearchApi',
      searchApiSearchDescription:
        'A Google web search component powered by SearchApi. Each result carries a title, URL, snippet and, when known, a publication date. Requires an API Key.',
      searchApiTimePeriod: 'Time period',
      searchApiTimePeriodTip:
        'Restrict results by how recently they were published.',
      searchApiTimePeriodAny: 'Any time',
      searchApiTimePeriodHour: 'Past hour',
      searchApiTimePeriodDay: 'Past day',
      searchApiTimePeriodWeek: 'Past week',
      searchApiTimePeriodMonth: 'Past month',
      searchApiTimePeriodYear: 'Past year',
      searchApiApiKeyTip: 'Required. Create an API Key at searchapi.io.',
      automatioSearch: 'Automatio',
      automatioSearchDescription:
        'Search the web with Automatio, an AI agent platform. Each result carries a title, URL, short preview and, when known, a date. Requires an API key.',
      automatioCountryTip:
        'Two-letter country code, such as us or de. Leave blank for no preference.',
      automatioLanguageTip:
        'Two-letter language code, such as en or de. Leave blank for no preference.',
      automatioApiKeyTip: 'Required. Create an API key at automatio.ai.',
      serpWizSearch: 'SerpWiz',
      serpWizSearchDescription:
        'Search Google with the SerpWiz Search API. Each result carries a title, URL, description and, when known, a publication date. Requires an API key.',
      serpWizTimePeriod: 'Time period',
      serpWizTimePeriodTip: 'Restrict results by publication time.',
      serpWizTimePeriodAny: 'Any time',
      serpWizTimePeriodHour: 'Past hour',
      serpWizTimePeriodDay: 'Past 24 hours',
      serpWizTimePeriodWeek: 'Past week',
      serpWizTimePeriodMonth: 'Past month',
      serpWizTimePeriodYear: 'Past year',
      serpWizApiKeyTip: 'Required. Create an API key at serpwiz.com.',
      exaSearch: 'Exa',
      exaSearchDescription:
        'A web search component powered by the Exa Search API. Each result carries a title, URL, highlights (the passages that best match the query) and, when known, a publication date. Requires an API Key.',
      exaSearchType: 'Search type',
      exaSearchTypeTip:
        'Auto balances quality and speed. Lite is a faster, lower-cost search for interactive agents.',
      exaSearchTypeAuto: 'Auto',
      exaSearchTypeLite: 'Lite',
      exaIncludeDomains: 'Include domains',
      exaIncludeDomainsTip:
        'Only return results from these domains. An entry can be a domain, a domain with a path, or a wildcard subdomain such as *.example.com. Separate several domains with semicolons.',
      exaExcludeDomains: 'Exclude domains',
      exaExcludeDomainsTip:
        'Never return results from these domains. Separate several domains with semicolons.',
      exaDomainPlaceholder: 'example.com',
      exaApiKeyTip: 'Required. Create an API Key at dashboard.exa.ai.',
      octenSearch: 'Octen',
      octenSearchDescription:
        'Search the live web with the Octen Web Search API. Each result carries a title, URL, an excerpt relevant to the query and, when known, a publication date. Requires an API Key.',
      octenTimeRange: 'Time range',
      octenTimeRangeTip: 'Restrict results to a recent time window.',
      octenTimeRangeAny: 'Any time',
      octenTimeRangeDay: 'Past day',
      octenTimeRangeWeek: 'Past week',
      octenTimeRangeMonth: 'Past month',
      octenTimeRangeYear: 'Past year',
      octenApiKeyTip: 'Required. Create an API Key at octen.ai.',
      gainflowSearch: 'Gainflow',
      gainflowSearchDescription:
        'Search the live web with the Gainflow Search API. Each result carries a title, URL, a snippet relevant to the query and, when known, a publication date. Requires an API Key.',
      gainflowFreshness: 'Freshness',
      gainflowFreshnessTip: 'Restrict results to a recent time window.',
      gainflowFreshnessAny: 'Any time',
      gainflowFreshnessDay: 'Past day',
      gainflowFreshnessWeek: 'Past week',
      gainflowFreshnessMonth: 'Past month',
      gainflowFreshnessYear: 'Past year',
      gainflowApiKeyTip:
        'Required. Create an API Key at app.gainflow.ai/api-keys.',
      battleTraining: 'battle.training',
      battleTrainingDescription:
        'Read the public battle.training arena API: ladder, bot, recent or live matches. No API Key required.',
      battleTrainingOperation: 'Operation',
      battleTrainingOperationTip:
        'Choose ladder for rankings, bot for one bot, matches for recent matches, or live for matches in progress.',
      battleTrainingOperationLadder: 'Ladder',
      battleTrainingOperationBot: 'Bot',
      battleTrainingOperationMatches: 'Recent matches',
      battleTrainingOperationLive: 'Live matches',
      battleTrainingBotName: 'Bot name',
      battleTrainingBotNameTip:
        'Required for Bot profile; optional filter for Recent matches; ignored for Ladder and Live.',
      famulor: 'Famulor',
      famulorDescription:
        'Famulor Voice AI (AgentOS: One AI agent. Every channel.). Read assistants, calls and transcripts, campaigns, leads, phone numbers, knowledge bases, and the balance through the Famulor Platform API v1. Write actions, including outbound calls, run only when Allow write actions is on.',
      famulorOperation: 'Operation',
      famulorOperationTip:
        'The Famulor operation to run. list_operations lists every supported operation and its arguments without calling the API.',
      famulorId: 'ID',
      famulorIdTip:
        'Resource id for get operations, or the campaign id for the campaign lead operations.',
      famulorLeadId: 'Lead ID',
      famulorLeadIdTip:
        'Campaign lead id for get_campaign_lead and update_campaign_lead.',
      famulorAssistantId: 'Assistant ID',
      famulorAssistantIdTip:
        'Assistant id, required for create_call and an optional filter for list_calls and list_phone_numbers.',
      famulorToNumber: 'To number',
      famulorToNumberTip:
        'Destination phone number in E.164 format for create_call, for example +4930123456.',
      famulorSearch: 'Search',
      famulorSearchTip:
        'Free-text search for list_calls, list_leads, list_voices, and list_history.',
      famulorAllowWriteActions: 'Allow write actions',
      famulorAllowWriteActionsTip:
        'Off by default. When on, create_lead, add_campaign_leads, update_campaign_lead, and create_call may run. create_call places a real outbound phone call.',
      specStreamSearch: 'SpecStream',
      specStreamSearchDescription:
        'Search the live web with the SpecStream Search API and return ranked results with titles, URLs, and snippets. An API Key is required.',
      specStreamApiKeyTip: 'Required. Create an API Key at specstream.ai.',
      specStreamPassages: 'Passages',
      specStreamPassagesTip:
        'Also return extracted text passages from the top matching pages, so no separate fetch is needed.',
      specStreamExtract: 'SpecStream extract',
      specStreamExtractDescription:
        'Read a web page or document (PDF, Word, Excel) with the SpecStream Extract API and return its title and main text. An API Key is required.',
      specStreamExtractUrl: 'URL',
      specStreamExtractUrlTip:
        'The absolute HTTP or HTTPS URL of the page or document to read. As an agent tool, the agent supplies the URL.',
      scrapeDoExtract: 'Scrape.do extract',
      scrapeDoExtractDescription:
        'Read one web page with the Scrape.do API and return its title and text as Markdown. An API Key is required.',
      scrapeDoApiKeyTip: 'Required. Enter your Scrape.do API Key.',
      scrapeDoExtractUrl: 'URL',
      scrapeDoExtractUrlTip:
        'The absolute HTTP or HTTPS URL of the page to read. As an agent tool, the agent supplies the URL.',
      scrapeDoRender: 'Render JavaScript',
      scrapeDoRenderTip:
        'Open the page in a browser and run its JavaScript before reading it. Uses more Scrape.do credits per request.',
      scrapeDoSuper: 'Residential and mobile proxies',
      scrapeDoSuperTip:
        'Send the request through residential and mobile proxies. Uses more Scrape.do credits per request.',
      anySearchSearch: 'AnySearch',
      anySearchSearchDescription:
        'Web and vertical search through AnySearch: general web results, or finance, academic, code, legal and other verticals. Works without an API key.',
      anySearchDiscover: 'AnySearch Discover',
      anySearchDiscoverDescription:
        "Lists AnySearch's current domains and the vertical tags and params each one takes, so the Agent can choose a valid tag.",
      anySearchExtract: 'AnySearch Extract',
      anySearchExtractDescription:
        'Reads one web page through AnySearch and returns its text. Supports HTML, text, JSON and Markdown (not PDF or Office files). Works without an API key.',
      oneCLIRequest: 'OneCLI',
      oneCLIRequestDescription:
        'Lets the Agent call an API without holding its key. The request goes through the OneCLI gateway, which adds the key from your vault. Only the services you gave the agent session can be reached, and ending or pausing the session in OneCLI stops the calls.',
      oneCLISessionToken: 'Session token',
      oneCLISessionTokenTip:
        'The token of a OneCLI agent session. It starts with oc_agent_. It is not an API key: it works only for the services the session was given, until the session ends.',
      oneCLIApiUrl: 'OneCLI API URL',
      oneCLIApiUrlTip:
        'Leave empty for OneCLI Cloud. For a self-hosted OneCLI, enter the address of its API.',
      anySearchExtractUrl: 'URL',
      anySearchExtractUrlTip:
        'The absolute HTTP or HTTPS URL of the page to read. As an agent tool, the agent supplies the URL.',
      anySearchApiKeyTip:
        "Optional. AnySearch works without a key. Add one to use your account's quota; service limits apply.",
      anySearchZone: 'Zone',
      anySearchZoneTip:
        "The region to search. Leave it unset to use AnySearch's default. As an agent tool, the agent can pick a zone for each call.",
      anySearchZoneUnset: 'Not set',
      anySearchZoneIntl: 'International',
      anySearchZoneCn: 'China',
      anySearchLanguage: 'Language',
      anySearchLanguageTip:
        "The preferred result language, such as en or zh-CN. Leave it blank to use AnySearch's default. As an agent tool, the agent can pick a language for each call.",
      datacircle: 'Datacircle',
      datacircleDescription:
        'Find the best GTM APIs with Datacircle: list every API, see who is best for each and search every plan. No API Key is needed.',
      datacircleApi: 'API',
      datacircleApiTip:
        'The API whose plans to list, such as Employee email or email-finder. Leave it and the query empty to list every API with its best plan. As an agent tool, the agent picks the API for each call.',
      datacircleSort: 'Sort by',
      datacircleSortTip:
        'Score puts the best plans first. Price puts the lowest price per 1,000 first. Provider sorts by name. As an agent tool, the agent can change the order for each call.',
      datacircleSortScore: 'Score',
      datacircleSortPrice: 'Price',
      datacircleSortProvider: 'Provider',
      docGenerator: 'Doc Generator',
      docGeneratorDescription: `Generate a file from Markdown content.`,
      subtitle: 'Subtitle',
      logoImage: 'Logo Image',
      logoPosition: 'Logo Position',
      logoWidth: 'Logo Width',
      logoHeight: 'Logo Height',
      fontFamily: 'Font Family',
      fontSize: 'Font Size',
      titleFontSize: 'Title Font Size',
      pageSize: 'Page Size',
      orientation: 'Orientation',
      marginTop: 'Margin Top',
      marginBottom: 'Margin Bottom',
      filename: 'Filename',
      outputDirectory: 'Output Directory',
      addPageNumbers: 'Add Page Numbers',
      addTimestamp: 'Add Timestamp',
      watermarkText: 'Watermark Text',
      headerText: 'Header Text',
      footerText: 'Footer Text',
      contentPlaceholder: 'Enter markdown content...',
      filenamePlaceholder: 'document.ext (auto-generated if empty)',
      contentRequired: 'Content is required',
      fontSizeMin: 'Font size must be at least 12',
      channel: 'Channel',
      channelTip: `Perform text search or news search on the component's input`,
      text: 'Text',
      news: 'News',
      messageHistoryWindowSize: 'Message window size',
      messageHistoryWindowSizeTip:
        'Controls how much recent conversation history is available to the selected model as context. Larger windows use more tokens and may include unrelated context.',
      wikipedia: 'Wikipedia',
      pubMed: 'PubMed',
      pubMedDescription:
        'A component that searches from https://pubmed.ncbi.nlm.nih.gov/, allowing you to specify the number of search results using TopN. It supplements the existing datasets.',
      bGPT: 'BGPT',
      bGPTDescription:
        'Search scientific papers via BGPT and return structured evidence from full-text studies: methods, sample sizes, limitations, conflicts of interest, data availability, blind spots, and falsification prompts. Optional API Key after the free tier.',
      bgptApiKey: 'API Key',
      bgptApiKeyTip:
        'Optional. Leave blank for the free tier (first 50 results).',
      bgptDaysBack: 'Days back',
      bgptDaysBackTip: 'Optional recency filter (e.g. 365 for the last year).',
      email: 'Email',
      emailTip:
        'E-mail is optional. If left empty, a default E-mail address is used for PubMed requests.',
      arXiv: 'ArXiv',
      arXivDescription:
        'A component that searches from https://arxiv.org/, allowing you to specify the number of search results using TopN. It supplements the existing datasets.',
      sortBy: 'Sort by',
      submittedDate: 'Submitted date',
      lastUpdatedDate: 'Last updated date',
      relevance: 'Relevance',
      google: 'Google',
      googleDescription:
        'A component that searches from https://www.google.com/, allowing you to specify the number of search results using TopN. It supplements the existing datasets. Please note that this requires an API Key from serpapi.com.',
      bing: 'Bing',
      bingDescription:
        'A component that searches from https://www.bing.com/, allowing you to specify the number of search results using TopN. It supplements the existing datasets. Please note that this requires an API Key from microsoft.com.',
      apiKey: 'API Key',
      country: 'Country & region',
      language: 'Language',
      googleScholar: 'Google Scholar',
      googleScholarDescription:
        'A component that searches https://scholar.google.com/. You can use Top N to specify the number of search results.',
      yearLow: 'Year low',
      yearHigh: 'Year high',
      patents: 'Patents',
      data: 'Data',
      deepL: 'DeepL',
      deepLDescription:
        'A component that gets more specialized translations from https://www.deepl.com/.',
      authKey: 'Auth key',
      sourceLang: 'Source language',
      targetLang: 'Target language',
      gitHub: 'GitHub',
      gitHubDescription:
        'A component that searches for repositories from https://github.com/. You can use Top N to specify the number of search results.',
      baiduFanyi: 'BaiduFanyi',
      baiduFanyiDescription:
        'A component that gets specialized translations from https://fanyi.baidu.com/.',
      appid: 'App ID',
      secretKey: 'SECRET KEY',
      domain: 'Domain',
      transType: 'Translation type',
      baiduSecretKeyOptions: {
        translate: 'General translation',
        fieldtranslate: 'Field translation',
      },
      baiduDomainOptions: {
        it: 'Information technology',
        finance: 'Financial and economics',
        machinery: 'Machinery manufacturing',
        senimed: 'Biomedicine',
        novel: 'Online literature',
        academic: 'Academic paper',
        aerospace: 'Aerospace',
        wiki: 'Humanities and social sciences',
        news: 'News and information',
        law: 'Laws and regulations',
        contract: 'Contract',
      },
      baiduSourceLangOptions: {
        auto: 'Auto detect',
        zh: 'Chinese',
        en: 'English',
        yue: 'Cantonese',
        wyw: 'Classical Chinese',
        jp: 'Japanese',
        kor: 'Korean',
        fra: 'French',
        spa: 'Spanish',
        th: 'Thai',
        ara: 'Arabic',
        ru: 'Russian',
        pt: 'Portuguese',
        de: 'German',
        it: 'Italian',
        el: 'Greek',
        nl: 'Dutch',
        pl: 'Polish',
        bul: 'Bulgarian',
        est: 'Estonian',
        dan: 'Danish',
        fin: 'Finnish',
        cs: 'Czech',
        rom: 'Romanian',
        slo: 'Slovenian',
        swe: 'Swedish',
        hu: 'Hungarian',
        cht: 'Traditional Chinese',
        vie: 'Vietnamese',
      },
      qWeather: 'QWeather',
      qWeatherDescription:
        'A component that retrieves weather information, such as temperature and air quality, from https://www.qweather.com/.',
      lang: 'Language',
      type: 'Type',
      webApiKey: 'Web API Key',
      userType: 'User type',
      timePeriod: 'Time period',
      qWeatherLangOptions: {
        zh: 'Simplified Chinese',
        'zh-hant': 'Traditional Chinese',
        en: 'English',
        de: 'German',
        es: 'Spanish',
        fr: 'French',
        it: 'Italian',
        ja: 'Japanese',
        ko: 'Korean',
        ru: 'Russian',
        hi: 'Hindi',
        th: 'Thai',
        ar: 'Arabic',
        pt: 'Portuguese',
        bn: 'Bengali',
        ms: 'Malay',
        nl: 'Dutch',
        el: 'Greek',
        la: 'Latin',
        sv: 'Swedish',
        id: 'Indonesian',
        pl: 'Polish',
        tr: 'Turkish',
        cs: 'Czech',
        et: 'Estonian',
        vi: 'Vietnamese',
        fil: 'Filipino',
        fi: 'Finnish',
        he: 'Hebrew',
        is: 'Icelandic',
        nb: 'Norwegian',
      },
      qWeatherTypeOptions: {
        weather: 'Weather forecast',
        indices: 'Weather life index',
        airquality: 'Air quality',
      },
      qWeatherUserTypeOptions: {
        free: 'Free subscriber',
        paid: 'Paid subscriber',
      },
      qWeatherTimePeriodOptions: {
        now: 'Now',
        '3d': '3 days',
        '7d': '7 days',
        '10d': '10 days',
        '15d': '12 days',
        '30d': '30 days',
      },
      publish: 'API',
      exeSQL: 'Execute SQL',
      exeSQLDescription:
        'A component that performs SQL queries on a relational database, supporting querying from MySQL, PostgreSQL, or MariaDB.',
      dbType: 'Database type',
      database: 'Database',
      username: 'Username',
      userId: 'User ID',
      host: 'Host',
      port: 'Port',
      password: 'Password',
      switch: 'Switch',
      logicalOperator: 'Logical operator',
      switchOperatorOptions: {
        equal: 'Equals',
        notEqual: 'Not equal',
        gt: 'Greater than',
        ge: 'Greater equal',
        lt: 'Less than',
        le: 'Less equal',
        contains: 'Contains',
        notContains: 'Not contains',
        startWith: 'Starts with',
        endWith: 'Ends with',
        empty: 'Is empty',
        notEmpty: 'Not empty',
        in: 'In',
        notIn: 'Not in',
        is: 'Is',
        isNot: 'Is not',
      },
      switchLogicOperatorOptions: {
        and: 'AND',
        or: 'OR',
      },
      operator: 'Operator',
      value: 'Value',
      useTemplate: 'Use',
      wenCai: 'WenCai',
      queryType: 'Query type',
      wenCaiDescription:
        'A component that obtains financial information, including stock prices and funding news, from a wide range of financial websites.',
      wenCaiQueryTypeOptions: {
        stock: 'stock',
        zhishu: 'index',
        fund: 'fund',
        hkstock: 'Hong Kong shares',
        usstock: 'US stock market',
        threeboard: 'New OTC market',
        conbond: 'Convertible bond',
        insurance: 'insurance',
        futures: 'futures',
        lccp: 'Financing',
        foreign_exchange: 'Foreign currency',
      },
      akShare: 'AkShare',
      akShareDescription:
        'A component that obtains news about stocks from https://www.eastmoney.com/.',
      yahooFinance: 'YahooFinance',
      yahooFinanceDescription:
        'A component that queries information about a publicly traded company using its ticker symbol.',
      crawler: 'Web crawler',
      crawlerDescription:
        'A component that crawls HTML source code from a specified URL.',
      proxy: 'Proxy',
      crawlerResultOptions: {
        html: 'Html',
        markdown: 'Markdown',
        content: 'Content',
      },
      extractType: 'Extract type',
      info: 'Info',
      history: 'History',
      financials: 'Financials',
      balanceSheet: 'Balance sheet',
      cashFlowStatement: 'Cash flow statement',
      jin10: 'Jin10',
      jin10Description:
        'A component that retrieves financial information from the Jin10 Open Platform, including news updates, calendars, quotes, and references.',
      flashType: 'Flash type',
      filter: 'Filter',
      contain: 'Contain',
      calendarType: 'Calendar type',
      calendarDatashape: 'Calendar datashape',
      symbolsDatatype: 'Symbols datatype',
      symbolsType: 'Symbols type',
      jin10TypeOptions: {
        flash: 'Quick news',
        calendar: 'Calendar',
        symbols: 'quotes',
        news: 'reference',
      },
      jin10FlashTypeOptions: {
        '1': 'Market news',
        '2': 'Futures news',
        '3': 'US-Hong Kong news',
        '4': 'A-Share news',
        '5': 'Commodities & Forex news',
      },
      jin10CalendarTypeOptions: {
        cj: 'Macroeconomic data calendar',
        qh: 'Futures calendar',
        hk: 'Hong Kong stock market calendar',
        us: 'US stock market calendar',
      },
      jin10CalendarDatashapeOptions: {
        data: 'Data',
        event: 'Event',
        holiday: 'Holiday',
      },
      jin10SymbolsTypeOptions: {
        GOODS: 'Commodity quotes',
        FOREX: 'Forex quotes',
        FUTURE: 'International market quotes',
        CRYPTO: 'Cryptocurrency quotes',
      },
      jin10SymbolsDatatypeOptions: {
        symbols: 'Commodity list',
        quotes: 'Latest market quotes',
      },
      concentrator: 'Concentrator',
      concentratorDescription:
        'A component that receives the output from the upstream component and passes it on as input to the downstream components.',
      tuShare: 'TuShare',
      tuShareDescription:
        'A component that obtains financial news briefs from mainstream financial websites, aiding industry and quantitative research.',
      tuShareSrcOptions: {
        sina: 'Sina',
        wallstreetcn: 'wallstreetcn',
        '10jqka': 'Straight flush',
        eastmoney: 'Eastmoney',
        yuncaijing: 'YUNCAIJING',
        fenghuang: 'FENGHUANG',
        jinrongjie: 'JRJ',
      },
      token: 'Token',
      src: 'Source',
      startDate: 'Start date',
      endDate: 'End date',
      keyword: 'Keyword',
      note: 'Note',
      noteDescription: 'Note',
      notePlaceholder: 'Please enter a note',
      invoke: 'HTTP request',
      invokeDescription: `A component capable of calling remote services, using other components' outputs or constants as inputs.`,
      url: 'Url',
      method: 'Method',
      timeout: 'Timeout',
      headers: 'Headers',
      cleanHtml: 'Clean HTML',
      cleanHtmlTip:
        'If the response is HTML formatted and only the primary content wanted, please toggle it on.',
      invalidUrl:
        'Must be a valid URL or URL with variable placeholders in the format {variable_name} or {component@variable}',
      reference: 'Reference',
      input: 'Input',
      output: 'Output',
      parameter: 'Parameter',
      invokeParamsHint:
        'Keys are parameter names and values accept any JSON value. Reference an upstream variable with {"$ref": "variable"}.',
      invokeParamsQueryHint:
        'GET and DELETE append these parameters to the URL as query parameters.',
      invokeParamsBodyHint:
        'POST and PUT send these parameters as the JSON request body.',
      invokeParamsInvalidJson: 'Parameters must be valid JSON.',
      invokeParamsNotObject:
        'Parameters must be a JSON object keyed by parameter name.',
      invokeParamsBlankKey: 'Parameter name cannot be empty.',
      invokeParamsNullValue: 'Value cannot be null.',
      invokeParamsEmptyValue: 'Value cannot be an empty string.',
      invokeParamsInvalidRef:
        'A reference must be written as {"$ref": "variable"} with a non-empty variable name.',
      invokeParamsInvalidRefType:
        'The reference type must be "string" or "object".',
      invokeParamsKeyDuplicate: 'Parameter name already exists.',
      invokeParamsNameRequired: 'Enter a parameter name.',
      invokeParamsRefRequired: 'Select a variable to reference.',
      howUseId: 'How to use agent ID?',
      content: 'Content',
      operationResults: 'Operation results',
      autosaved: 'Autosaved',
      optional: 'Optional',
      pasteFileLink: 'Paste file link',
      testRun: 'Test run',
      captureModelInputs: 'Capture model inputs',
      captureModelInputsHint:
        'Test runs execute the agent and its tools. Expanding or copying captured inputs does not run them again.',
      modelInputs: 'Model inputs',
      modelInputSummary:
        'Recorded entries: {{count}} · Omitted calls: {{omittedCount}}',
      noModelInputs: 'No model calls were captured in this run.',
      modelInputsUnavailable: 'Model inputs are unavailable for this run.',
      testRunError: 'Test run failed ({{code}}): {{message}}',
      template: 'Template',
      templateDescription:
        'A component that formats the output of other components.1. Supports Jinja2 templates, will first convert the input to an object and then render the template, 2. Simultaneously retains the original method of using {parameter} string replacement',
      emailComponent: 'Email',
      emailDescription: 'Send an email to a specified address.',
      smtpServer: 'SMTP host',
      smtpPort: 'SMTP port',
      senderEmail: 'From email address',
      smtpUsername: 'SMTP login username',
      authCode: 'SMTP password / app password',
      senderName: 'From display name',
      toEmail: 'Recipient email',
      ccEmail: 'CC email',
      emailSubject: 'Subject',
      emailContent: 'Content',
      smtpServerRequired: 'Please input SMTP server address',
      senderEmailRequired: 'Please input sender email',
      authCodeRequired: 'Please input authorization code',
      toEmailRequired: 'Please input recipient email',
      emailContentRequired: 'Please input email content',
      emailSentSuccess: 'Email sent successfully',
      emailSentFailed: 'Failed to send email',
      dynamicParameters: 'Dynamic parameters',
      jsonFormatTip:
        'Upstream component should provide JSON string in following format:',
      toEmailTip: 'to_email: Recipient email (Required)',
      ccEmailTip: 'cc_email: CC email',
      subjectTip: 'subject: Email subject',
      contentTip: 'content: Email content',
      jsonUploadTypeErrorMessage: 'Please upload json file',
      jsonUploadContentErrorMessage: 'json file error',
      jsonUploadCategoryMismatch:
        'The JSON file type does not match the current tab. Please switch to the corresponding tab and import again.',
      nameExists: 'Name already exists',
      iteration: 'Iteration',
      iterationDescription: `A looping component that iterates over an input array and executes a defined logic for each item.`,
      delimiterTip: `
This delimiter is used to split the input text into several text pieces echo of which will be performed as input item of each iteration.`,
      delimiterOptions: {
        comma: 'Comma',
        lineBreak: 'Line break',
        tab: 'Tab',
        underline: 'Underline',
        diagonal: 'Forward slash',
        minus: 'Dash',
        semicolon: 'Semicolon',
      },
      addVariable: 'Add variable',
      variableSettings: 'Variable settings',
      systemPrompt: 'System prompt',
      userPrompt: 'User prompt',
      tagFile: 'Tag file',
      tagFileTip:
        'Automatically extracts up to N relevant tags per chunk to improve retrieval accuracy. Supports XLSX, XLS, CSV, and TXT files, with two columns for text and tags. Separate multiple tags with commas. No header required. Tag extraction may consume additional tokens. The original chunk is preserved if extraction fails. For details, see https://ragflow.io/docs/dataset_configuration#content-enhancement-configuration.',
      addCategory: 'Add category',
      categoryName: 'Category name',
      nextStep: 'Next step',
      variableExtractDescription:
        'Extract user information into global variable throughout the conversation',
      variableExtract: 'Variables',
      variables: 'Variables',
      variablesTip: `Set the clear json key variable with a value of empty. e.g.
      {
        "UserCode":"",
        "NumberPhone":""
      }`,
      datatype: 'MINE type of the HTTP request',
      insertVariableTip: `Enter / Insert variables`,
      mergePath: 'Merge path',
      mergePathTip:
        'When enabled, a dot suffix immediately after a variable is merged into a path query, such as {node@result.name}.',
      historyVersion: 'Versions',
      version: {
        created: 'Created',
        details: 'Version details',
        dsl: 'DSL',
        download: 'Download',
        loadFailed: 'Failed to load the version; it may have been deleted',
        version: 'Version',
        select: 'No version selected',
        label: 'Pipeline version',
        latest: 'Latest version',
        noPublished: 'No published versions',
        filterByAlias: 'Filter by alias',
        alias: 'Alias',
        addAlias: 'Add alias',
        editAlias: 'Edit alias',
        editAliasDescription:
          'Give this version a memorable alias so you can find it quickly later.',
        outdated:
          'The configured pipeline version is not the latest and will not be updated automatically.',
        multipleExtractorsPublishHint:
          'Cannot publish: a pipeline supports at most 1 Extractor component. Please keep only 1 Extractor node.',
        multipleExtractorsVersionHint: 'Multiple Extractors, unavailable',
        delete: 'Delete version',
        deleteConfirmTitle: 'Delete this version?',
        deleteConfirmContent:
          'Deleting a version that a dataset or file is bound to will make that file unparseable. This cannot be undone.',
        deleteAgentConfirmContent:
          'If this agent is embedded in a website or serving external traffic, deleting its latest published version will roll back or interrupt the live service. Your current canvas is not affected. This cannot be undone.',
        restore: 'Restore as current draft',
        restoreConfirmTitle: 'Restore this version as the current agent?',
        restoreConfirmContent:
          'The current agent DSL will be replaced by this version. Save again to create a new version.',
      },
      canvas: 'Canvas',
      setting: 'Settings',
      settings: {
        agentSetting: 'Agent settings',
        title: 'Name',
        description: 'Description',
        upload: 'Upload',
        photo: 'Avatar',
        permissions: 'Permission',
        permissionsTip: 'You can set the permissions of the team members here.',
        me: 'Only Me',
        team: 'Team',
      },
      noMoreData: 'No more data',
      searchAgentPlaceholder: 'Search agent',
      footer: {
        profile: 'All rights reserved @ React',
      },
      layout: {
        file: 'file',
        knowledge: 'knowledge',
        chat: 'chat',
      },
      prompt: 'Prompt',
      promptTip:
        'Use the system prompt to describe the task for the LLM, specify how it should respond, and outline other miscellaneous requirements. The system prompt is often used in conjunction with keys (variables), which serve as various data inputs for the LLM. Use a forward slash `/` or the (x) button to show the keys to use.',
      promptMessage: 'Prompt is required',
      infor: 'Information run',
      knowledgeBasesTip:
        'Select the datasets to associate with this chat assistant, or choose variables containing dataset IDs below.',
      knowledgeBaseVars: 'Dataset variables',
      code: 'Code',
      codeDescription: 'It allows developers to write custom Python logic.',
      dataOperations: 'Data operations',
      dataOperationsDescription: 'Perform various operations on a Data object.',
      listOperations: 'List operations',
      listOperationsDescription: 'Perform operations on a list.',
      variableAssigner: 'Variable assigner',
      variableAssignerDescription:
        'This component performs operations on Data objects, including extracting, filtering, and editing keys and values in the Data.',
      variableAggregator: 'Variable aggregator',
      variableAggregatorDescription: `
This process aggregates variables from multiple branches into a single variable to achieve unified configuration for downstream nodes.`,
      inputVariables: 'Input variables',
      runningHintText: 'is running...🕞',
      openingSwitch: 'Opening switch',
      openingCopy: 'Opening greeting',
      openingSwitchTip:
        'Your users will see this welcome message at the beginning.',
      modeTip: 'The mode defines how the workflow is initiated.',
      mode: 'Mode',
      conversational: 'Conversational',
      task: 'Task',
      beginInputTip:
        'Input parameters defined here can be accessed by components in the downstream workflow.',
      query: 'Query variables',
      switchPromptMessage:
        'The prompt words will change. Please confirm whether you want to discard the existing prompt words?',
      queryRequired: 'Query is required',
      highlight: 'Highlight',
      highlightTip:
        'Mark the matched words in retrieved chunks. The highlight text is returned with each chunk.',
      queryTip: 'Select the variable you want to use',
      agent: 'Agent',
      addAgent: 'Add agent',
      agentDescription:
        'Builds agent components equipped with reasoning, tool usage, and multi-agent collaboration. ',
      maxRecords: 'Max records',
      createAgent: 'Agent flow',
      stringTransform: 'Text processing',
      userFillUp: 'Await response',
      userFillUpDescription: `Pauses the workflow and waits for the user's message before continuing.`,
      codeExec: 'Code',
      tavilySearch: 'Tavily search',
      tavilySearchDescription: 'Search results via Tavily service.',
      queritSearch: 'Querit search',
      queritSearchDescription:
        'Search the web with Querit and return source-backed results for agents.',
      queritContents: 'Querit contents',
      queritContentsDescription:
        'Crawl web pages with Querit and return their contents.',
      tavilyExtract: 'Tavily extract',
      tavilyExtractDescription: 'Tavily Extract',
      log: 'Log',
      management: 'Management',
      import: 'Import',
      export: 'Export',
      seconds: 'Seconds',
      subject: 'Subject',
      tag: 'Tag',
      tagPlaceholder: 'Please enter tag',
      descriptionPlaceholder: 'Please enter description',
      line: 'Single-line text',
      paragraph: 'Paragraph text',
      options: 'Dropdown options',
      file: 'File upload',
      integer: 'Number',
      boolean: 'Boolean',
      object: 'JSON object',

      logTimeline: {
        begin: 'Ready to begin',
        agent: 'Agent is thinking',
        userFillUp: 'Waiting for you',
        retrieval: 'Looking up knowledge',
        message: 'Agent says',
        awaitResponse: 'Waiting for you',
        switch: 'Choosing the best path',
        iteration: 'Batch processing',
        categorize: 'Categorising info',
        code: 'Running a quick script',
        textProcessing: 'Tidying up text',
        tavilySearch: 'Searching the web',
        queritSearch: 'Searching the web with Querit',
        queritContents: 'Reading web pages with Querit',
        anySearchSearch: 'Searching with AnySearch',
        anySearchDiscover: 'Looking up AnySearch verticals',
        anySearchExtract: 'Reading the page with AnySearch',
        oneCLIRequest: 'Calling an API through OneCLI',
        tavilyExtract: 'Reading the page',
        exeSQL: 'Querying database',
        google: 'Searching the web',
        wikipedia: 'Searching Wikipedia',
        googleScholar: 'Academic search',
        gitHub: 'Searching GitHub',
        email: 'Sending email',
        httpRequest: 'Calling an API',
        wenCai: 'Querying financial data',
      },
      goto: 'Fail branch',
      comment: 'Default value',
      sqlStatement: 'SQL statement',
      sqlStatementTip:
        'Write your SQL query here. You can use variables, raw SQL, or mix both using variable syntax.',
      frameworkPrompts: 'Framework',
      release: 'Publish',
      confirmPublish: 'Confirm publish',
      publishIngestionPipeline:
        'You are about to publish this Ingestion pipeline.',
      publishAgent: 'You are about to publish this agent',
      lastPublished: 'Last published',
      createFromBlank: 'Create from blank',
      createFromTemplate: 'Create from template',
      importJsonFile: 'Import JSON file',
      copyOfAgentName: '{{name}} (copy)',
      ceateAgent: 'Workflow',
      createPipeline: 'Ingestion pipeline',
      createIngestionPipeline: 'Create ingestion pipeline',
      createWorkflow: 'Create workflow',
      createDialogDescription: 'Complete the form to continue.',
      createCompilationOperator: 'Create compilation operator',
      tabList: {
        ingestionPipeline: 'Pipeline',
        compilationOperator: 'Compilation',
        workflow: 'Workflow',
      },
      parser: 'Parser',
      parserDescription:
        'Extracts raw text and structure from files for downstream processing.',
      tokenizer: 'Indexer',
      nodeFormInvalid: 'Invalid settings, please fix them first',
      apiKeyRequired: 'Please enter the API Key',
      apiKeyMissing: 'No API key configured, please enter one first',
      agentToolsMissing: 'Agent tools contain an empty entry',
      agentModelMissing: 'No model selected, please choose one first',
      extractorModelMissing: 'No model selected, please choose one first',
      extractorKeywordsTopNMissing:
        'Auto keywords is enabled, please set the number of keywords to extract (at least 1)',
      extractorQuestionsTopNMissing:
        'Auto-question is enabled, please set the number of questions to generate (at least 1)',
      extractorTagsTopNMissing:
        'Auto tags is enabled, please set the number of tags (at least 1)',
      extractorTagFileMissing:
        'Auto tags is enabled, please select a tag file first',
      retrievalDatasetMissing: 'No dataset selected, please choose one first',
      retrievalMemoryMissing: 'No memories selected, please choose them first',
      checklist: 'Checklist',
      checklistEmpty: 'No issues found',
      checklistTitle: 'The following issues may affect running or publishing',
      loopRowsIncomplete:
        'Complete the loop variables and termination conditions',
      iterationOutputsIncomplete:
        'Complete the iteration output names and references',
      issueNotConnected: 'This step is not connected to anything',
      issueVariableInvalid: 'Invalid variable: {{variable}}',
      memoryUnavailable:
        'The selected memory is unavailable (deleted), please re-select',
      retrievalTemplateDatasetHint:
        'This template contains {{num}} retrieval step(s) without a bound dataset. Pick one below and it will be applied to all of them; you can still adjust each retrieval on the agent after creation.',
      retrievalTemplateMemoryHint:
        'This template contains {{num}} retrieval step(s) without bound memories. Pick memories below and they will be applied to all of them; you can still adjust each retrieval on the agent after creation.',
      retrievalDatasetRequired: 'Please select a knowledge base first',
      retrievalMemoryRequired: 'Please select memories first',
      tokenizerDescription:
        'Transforms text into the required data structure (e.g., vector embeddings for Embedding Search) depending on the chosen search method.',
      generalChunkerDescription:
        'A general-purpose chunking method for most document types, with flexible control over chunk size, overlap, and context.',
      tokenChunker: 'Token Chunker',
      tokenChunkerDescription:
        'Split text into chunks by token length with optional delimiters and overlap.',
      titleChunkerDescription:
        'Split documents into sections by title hierarchy. Define heading levels with regex rules, then choose Hierarchy or Group mode to control how chunks are structured.',
      titleChunker: 'Title Chunker',
      manualChunkerDescription:
        'A chunking method for manual-style documents such as product manuals and user guides, with structure-aware splitting that preserves relevant context.',
      oneChunkerDescription: 'Keep the document in one chunk.',
      qAChunkerDescription: 'Create a chunk for each question and answer.',
      tableChunkerDescription:
        'No additional configuration is required for this chunker.',
      pageChunkerDescription:
        'Keep the page or slide boundaries provided by the parser.',
      extractor: 'Extractor',
      extractorDescription:
        'Use an LLM to extract structured insights from document chunks—such as summaries, classifications, etc.',
      compiler: 'Compiler',
      compilerDescription:
        'Compiles document chunks using knowledge compilation templates into structured artifacts.',
      memoryMessage: 'Message',
      memoryMessageDescription:
        'Starts a memory pipeline: publishes the conversation a memory task is processing so the extraction nodes downstream can read it.',
      outputFormat: 'Output format',
      fileFormatOptions: {
        pdf: 'PDF',
        spreadsheet: 'Spreadsheet',
        image: 'Image',
        email: 'Email',
        markdown: 'Markdown',
        'text&markdown': 'Text & Markup',
        'text&code': 'Text & Code',
        html: 'HTML',
        word: 'Word',
        doc: 'DOC',
        docx: 'DOCX',
        slides: 'PPTX',
        audio: 'Audio',
        video: 'Video',
      },
      addFileType: 'Add file type',
      atLeastOneFileType: 'At least one file type is required',
      fields: 'Field',
      rule: 'Rule',
      addRule: 'Add rule',
      group: 'Group',
      hierarchy: 'Hierarchy',
      addRegularExpressions: 'Add regular expressions',
      regularExpressions: 'Regular Expressions',
      overlappedPercent: 'Overlapped percent (%)',
      tableRowsPerChunk: 'Rows per chunk',
      tableRowsPerChunkUnit: 'rows',
      tableRowsPerChunkRangeMessage:
        'Enter an integer between {{min}} and {{max}}',
      tableRowsPerChunkTip:
        'Number of non-empty data rows grouped into each chunk.',
      tableChunkerIncludeHeader: 'Include header and caption in each chunk',
      tableChunkerIncludeHeaderDescription:
        'Repeat the table header rows (preserving merged multi-level headers) and caption in every chunk. When off, chunks contain data rows only.',
      searchMethod: 'Search method',
      searchMethodTip: `Defines how the content can be searched — by full-text, embedding, or both.
The Indexer will store the content in the corresponding data structures for the selected methods.`,
      // file: 'File',
      parserMethod: 'Parser',
      tableResultType: 'Table result type',
      markdownImageResponseType: 'Markdown image response type',
      // systemPrompt: 'System Prompt',
      systemPromptPlaceholder:
        'Enter system prompt for image analysis, if empty the system default value will be used',
      running: 'Running',
      summary: 'Summary',
      keywords: 'Auto keywords',
      questions: 'Auto-question',
      metadata: 'Metadata',
      fieldName: 'Result destination',
      enableSummary: 'Enable Summary',
      useBuiltInTemplate: 'Use built-in template',
      prompts: {
        system: {
          keywords: `Role
You are a text analyzer.

Task
Extract the most important keywords/phrases of a given piece of text content.

Requirements
- Summarize the text content, and give the top {{ topn }} important keywords/phrases.
- The keywords MUST be in the same language as the given piece of text content.
- The keywords are delimited by ENGLISH COMMA.
- Output keywords ONLY.`,
          questions: `Role
You are a text analyzer.

Task
Propose {{ topn }} questions about a given piece of text content.

Requirements
- Understand and summarize the text content, and propose the top {{ topn }} important questions.
- The questions SHOULD NOT have overlapping meanings.
- The questions SHOULD cover the main content of the text as much as possible.
- The questions MUST be in the same language as the given piece of text content.
- One question per line.
- Output questions ONLY.`,
          summary: `Act as a precise summarizer. Your task is to create a summary of the provided content that is both concise and faithful to the original.

Key Instructions:
1. Accuracy: Strictly base the summary on the information given. Do not introduce any new facts, conclusions, or interpretations that are not explicitly stated.
2. Language: Write the summary in the same language as the source text.
3. Objectivity: Present the key points without bias, preserving the original intent and tone of the content. Do not editorialize.
4. Conciseness: Focus on the most important ideas, omitting minor details and fluff.`,
          metadata: `Extract important structured information from the given content. Output ONLY a valid JSON string with no additional text. If no important structured information is found, output an empty JSON object: {}.

Important structured information may include: names, dates, locations, events, key facts, numerical data, or other extractable entities.`,
        },
        user: {
          keywords: `Text Content
[Insert text here]`,
          questions: `Text Content
[Insert text here]`,
          summary: `Text to Summarize:
[Insert text here]`,
          metadata: `Content: [INSERT CONTENT HERE]`,
        },
      },
      cancel: 'Cancel',
      swicthPromptMessage:
        'The prompt word will change. Please confirm whether to abandon the existing prompt word?',
      tokenizerSearchMethodOptions: {
        full_text: 'Full-text',
        embedding: 'Embedding',
      },
      filenameEmbeddingWeight: 'Filename embedding weight',
      memoryWindowChars: 'Window characters',
      memoryWindowCharsTip:
        "A conversation is cut into compile units of this many characters, at a paragraph, line or sentence boundary — never mid-sentence. 3000 matches hindsight's retain chunker.",
      memoryWindowTurns: 'Window turns',
      memoryWindowTurnsTip:
        'Most conversation turns one window may hold. Default 30.',
      memoryWindowGapMinutes: 'Session gap (minutes)',
      memoryWindowGapMinutesTip:
        'A silence longer than this ends a window and starts another sitting. Default 30.',
      tokenizerFieldsOptions: {
        text: 'Processed text',
        keywords: 'Keywords',
        questions: 'Questions',
        summary: 'Augmented context',
      },
      imageParseMethodOptions: {
        ocr: 'OCR',
      },
      structuredOutput: {
        configuration: 'Configuration',
        structuredOutput: 'Structured output',
      },
      operations: 'Operations',
      operationsOptions: {
        selectKeys: 'Select keys',
        literalEval: 'Literal eval',
        combine: 'Combine',
        filterValues: 'Filter values',
        appendOrUpdate: 'Append or update',
        removeKeys: 'Remove keys',
        renameKeys: 'Rename keys',
      },
      ListOperationsOptions: {
        nth: 'Nth',
        head: 'Head',
        tail: 'Tail',
        sort: 'Sort',
        filter: 'Filter',
        dropDuplicates: 'Drop duplicates',
      },
      sortMethod: 'Sort method',
      strictMode: 'Strict mode',
      strictModeTip:
        'Off uses lenient behavior and returns an empty result for invalid n. On uses strict behavior and raises an error for out-of-range n.',
      SortMethodOptions: {
        asc: 'Ascending',
        desc: 'Descending',
      },
      variableAssignerLogicalOperatorOptions: {
        overwrite: 'Overwritten by',
        clear: 'Clear',
        set: 'Set',
        add: 'Add',
        subtract: 'Subtract',
        multiply: 'Multiply',
        divide: 'Divide',
        append: 'Append',
        extend: 'Extend',
        removeFirst: 'Remove first',
        removeLast: 'Remove last',
      },
      variableAssignerVariableMissing: 'Variable is required',
      variableAssignerOperatorMissing: 'Operator is required',
      variableAssignerParameterMissing: 'Parameter is required',
      webhook: {
        name: 'Webhook',
        endpoint: 'Endpoint',
        testEndpoint: 'Test endpoint',
        personalUrl: 'Personal webhook URL',
        credentialDescription:
          'Anyone with this URL can run the agent as you. Keep it secret; creating a new URL invalidates the old one.',
        createCredential: 'Create or rotate URL',
        revokeCredential: 'Revoke my URL',
        credentialCreated:
          'Webhook URL created. Copy and store it now; it will not be shown again after you leave this page.',
        credentialRevoked: 'Webhook URL revoked.',
        credentialRequestFailed: 'Unable to update the webhook URL.',
        revokeCredentialTitle: 'Revoke your webhook URL?',
        revokeCredentialDescription:
          'Requests using this URL will stop working. You can create a new URL at any time.',
        methods: 'Methods',
        contentTypes: 'Content types',
        security: 'Security',
        schema: 'Schema',
        response: 'Response',
        executionMode: 'Execution mode',
        executionModeTip:
          'Accepted Response: The system returns an acknowledgment immediately after the request is validated, while the workflow continues to execute asynchronously in the background. /Final Response: The system returns a response only after the workflow execution is completed.',
        authMethods: 'Authentication methods',
        authType: 'Authentication type',
        allowAnonymous: 'Allow anonymous access',
        allowAnonymousTip:
          'Anyone with this webhook URL can trigger the agent when this is enabled.',
        limit: 'Request frequency limit',
        per: 'Time period',
        maxBodySize: 'Maximum body size',
        ipWhitelist: 'IP whitelist',
        tokenHeader: 'Token header',
        tokenValue: 'Token value',
        username: 'Username',
        password: 'Password',
        algorithm: 'Algorithm',
        secret: 'SECRET',
        issuer: 'Issuer',
        audience: 'Audience',
        requiredClaims: 'Required claims',
        header: 'Header',
        status: 'Status',
        headersTemplate: 'Headers template',
        bodyTemplate: 'Body template',
        basic: 'Basic',
        bearer: 'Bearer',
        apiKey: 'API Key',
        queryParameters: 'Query parameters',
        headerParameters: 'Header parameters',
        requestBodyParameters: 'Request body parameters',
        immediately: 'Accepted response',
        streaming: 'Final response',
        overview: 'Overview',
        logs: 'Logs',
        agentStatus: 'Agent status:',
      },
      saveToMemory: 'Save to memory',
      retrievalFrom: 'Retrieval from',
      id: 'ID',
      state: 'State',
      number: 'Number',
      latestDate: 'Latest date',
      createDate: 'Create date',
      noDataToExport: 'No data to export',
      success: 'Success',
      failed: 'Failed',
      logTitle: 'Title',
      conversationDetail: 'Conversation detail',
      user: 'User',
      assistant: 'Assistant',
    },
    llmTools: {
      bad_calculator: {
        name: 'Calculator',
        description:
          'A tool to calculate the sum of two numbers (will give wrong answer)',
        params: {
          a: 'The first number',
          b: 'The second number',
        },
      },
    },
    modal: {
      okText: 'Confirm',
      cancelText: 'Cancel',
    },
    mcp: {
      export: 'Export',
      import: 'Import',
      url: 'URL',
      serverType: 'Server type',
      addMCP: 'Add MCP',
      editMCP: 'Edit MCP',
      toolsAvailable: 'tools available',
      mcpServers: 'MCP servers',
      mcpServer: 'MCP server',
      customizeTheListOfMcpServers: 'Customize the list of MCP servers',
      cachedTools: 'cached tools',
      bulkManage: 'Bulk manage',
      exitBulkManage: 'Exit bulk manage',
      selected: 'Selected',
      noServerSelected: 'Please select at least one MCP server',
      preset: 'Preset',
      presetPlaceholder: 'Select a preset (optional)',
      presetTokenTip: 'Enter your API key in Authorization Token.',
      getApiKey: 'Get an API key',
    },
    search: {
      searchApps: 'Search apps',
      createSearch: 'Create search',
      searchGreeting: 'How can I help you today ？',
      profile: 'Hide Profile',
      locale: 'Locale',
      embedCode: 'Embed code',
      id: 'ID',
      copySuccess: 'Copy Success',
      welcomeBack: 'Welcome back',
      searchSettings: 'Search settings',
      name: 'Name',
      nameRequired: 'Name is required',
      avatar: 'Avatar',
      description: 'Description',
      datasets: 'Datasets',
      datasetRequired: 'At least one dataset is required',
      rerankModel: 'Rerank model',
      rerankModelRequired: 'Rerank model is required when rerank is enabled',
      AISummary: 'AI summary',
      modelRequired:
        'Model is required when AI summary, related search, or query mindmap is enabled',
      enableWebSearch: 'Enable web search',
      enableRelatedSearch: 'Enable related search',
      showQueryMindmap: 'Show query mindmap',
      embedApp: 'Embed app',
      relatedSearch: 'Related search',
      descriptionValue: 'You are an intelligent assistant.',
      okText: 'Save',
      cancelText: 'Cancel',
      chooseDataset: 'Please select a dataset first',
      selectLocalePlaceholder: 'Select a locale',
    },
    language: {
      portuguese: 'Portuguese',
      english: 'English',
      chinese: 'Chinese',
      spanish: 'Spanish',
      french: 'French',
      german: 'German',
      japanese: 'Japanese',
      korean: 'Korean',
      vietnamese: 'Vietnamese',
      russian: 'Russian',
      bulgarian: 'Bulgarian',
      arabic: 'Arabic',
      turkish: 'Turkish',
      dutch: 'Dutch',
      slovak: 'Slovak',
      czech: 'Czech',
    },
    pagination: {
      total: 'Total {{total}}',
      page: '{{page}} / Page',
    },
    dataflowParser: {
      result: 'Result',
      parseSummary: 'Parse summary',
      parseSummaryTip: 'Parser：DeepDoc',
      parserMethod: 'Parser method',
      outputFormat: 'Output format',
      rerunFromCurrentStep: 'Rerun from current step',
      rerunFromCurrentStepTip: 'Changes detected. Click to re-run.',
      confirmRerun: 'Confirm rerun process',
      confirmRerunModalContent: `
      <p class="text-sm text-text-disabled font-medium mb-2">
        You are about to rerun the process starting from the <span class="text-text-secondary">{{step}}</span> step.
      </p>
      <p class="text-sm mb-3 text-text-disabled">This will:</p><br />
      <ul class="list-disc list-inside space-y-1 text-sm text-text-secondary">
        <li>• Overwrite existing results from the current step onwards</li>
        <li>• Create a new log entry for tracking</li>
        <li>• Previous steps will remain unchanged</li>
      </ul>`,
      changeStepModalTitle: 'Step switch warning',
      changeStepModalContent: `
      <p>You are currently editing the results of this stage.</p>
      <p>If you switch to a later stage, your changes will be lost. </p>
      <p>To keep them, please click Rerun to re-run the current stage.</p> `,
      changeStepModalConfirmText: 'Switch Anyway',
      changeStepModalCancelText: 'Cancel',
      unlinkPipelineModalTitle: 'Unlink ingestion pipeline',
      unlinkPipelineModalConfirmText: 'Unlink',
      unlinkPipelineModalContent: `
      <p>Once unlinked, this Dataset will no longer be connected to the current ingestion pipeline.</p>
      <p>Files that are already being parsed  will continue until completion</p>
      <p>Files that are not yet parsed will no longer be processed</p> <br/>
      <p>Are you sure you want to proceed?</p> `,
      unlinkSourceModalTitle: 'Unlink data source',
      unlinkSourceModalContent: `
      <p>Are you sure to unlink this data source ？</p>`,
      unlinkSourceModalConfirmText: 'Unlink',
    },
    datasetOverview: {
      downloadTip: 'Files being downloaded from data sources. ',
      processingTip: 'Files being processed by ingestion pipeline.',
      totalFiles: 'Total files',
      downloading: 'Downloading',
      downloadSuccessTip: 'Total successful downloads',
      downloadFailedTip: 'Total failed downloads',
      processingSuccessTip: 'Total successfully processed files',
      processingFailedTip: 'Total failed processes',
      processing: 'Processing',
      noData: 'No log yet',
    },

    deleteModal: {
      delAgent: 'Delete agent',
      delDataset: 'Delete dataset',
      delSearch: 'Delete search',
      delFile: 'Delete file',
      delFiles: 'Delete files',
      delFilesContent: 'Selected {{count}} files',
      delChat: 'Delete chat',
      delMember: 'Delete member',
      delMemory: 'Delete memory',
    },

    empty: {
      noMCP: 'No MCP servers available',
      agentTitle: 'No agent app created yet',
      notFoundAgent: 'Agent app not found',
      datasetTitle: 'No dataset created yet',
      notFoundDataset: 'Dataset not found',
      chatTitle: 'No chat app created yet',
      notFoundChat: 'Chat app not found',
      searchTitle: 'No search app created yet',
      notFoundSearch: 'Search app not found',
      memoryTitle: 'No memory created yet',
      notFoundMemory: 'Memory not found',
      skillsTitle: 'No skill space created yet',
      notFoundSkills: 'Skill space not found',
      addNow: 'Add Now',
    },

    admin: {
      loginTitle: 'Admin console',
      title: 'RAGFlow',
      confirm: 'Confirm',
      close: 'Close',
      yes: 'Yes',
      no: 'No',
      delete: 'Delete',
      cancel: 'Cancel',
      reset: 'Reset',
      import: 'Import',
      description: 'Description',
      noDescription: 'No description',
      none: 'None',

      resourceType: {
        dataset: 'Dataset',
        chat: 'Chat',
        agent: 'Agent',
        search: 'Search',
        file: 'File',
        team: 'Team',
        memory: 'Memory',
      },

      permissionType: {
        enable: 'Enable',
        read: 'Read',
        write: 'Write',
        share: 'Share',
      },

      serviceStatus: 'Services',
      userManagement: 'Users',
      sandboxSettings: 'Sandbox',
      registrationWhitelist: 'Whitelist',
      roles: 'Roles',
      monitoring: 'Monitoring',

      sandboxSettingsPage: {
        description:
          'Configure your code execution sandbox provider. The sandbox is used by the Code component in agents.',
        providerSelection: 'Provider selection',
        providerSelectionDescription:
          'Choose a sandbox provider for code execution',

        namedProviderConfiguration: '{{name}} configuration',
        namedProviderConfigurationDescription:
          'Configure the connection settings for {{name}}.',

        saveConfiguration: 'Save configuration',
        saving: 'Saving...',

        testConnectionResultModal: {
          title: 'Connection test result',
          testing: 'Testing connection to sandbox provider...',
          success: 'Successfully connected to sandbox provider',
          failed: 'Failed to connect to sandbox provider',

          exitCode: 'Exit code',
          executionTime: 'Execution time',
          stdout: 'Standard output',
          stderr: 'Error output / stack trace',
        },

        testConnection: 'Test connection',
        testing: 'Testing...',
      },

      selectFile: 'Select file',
      noFileSelected: 'No file selected',

      back: 'Back',
      active: 'Active',
      inactive: 'Inactive',
      enable: 'Enable',
      disable: 'Disable',
      all: 'All',
      actions: 'Actions',
      newUser: 'New user',
      email: 'Email',
      name: 'Name',
      nickname: 'Name',
      nicknameMaxLength: 'Name must be at most 100 characters',
      status: 'Status',
      id: 'ID',
      serviceType: 'Service type',
      host: 'Host',
      port: 'Port',

      role: 'Role',
      user: 'User',
      userType: 'User type',
      superuser: 'Superuser',
      normalUser: 'Normal',

      createTime: 'Create time',
      lastLoginTime: 'Last login time',
      lastUpdateTime: 'Last update time',

      isAnonymous: 'Is anonymous',
      isSuperuser: 'Is superuser',

      deleteUser: 'Delete user',
      deleteUserConfirmation: 'Are you sure you want to delete this user?',

      createNewUser: 'Create new user',
      changePassword: 'Change password',
      newPassword: 'New password',
      confirmNewPassword: 'Confirm new password',
      password: 'Password',
      confirmPassword: 'Confirm password',

      invalidEmail: 'Please input a valid email address!',
      passwordRequired: 'Please input your password!',
      passwordMinLength: 'Password must be more than 8 characters.',
      confirmPasswordRequired: 'Please confirm your password!',
      confirmPasswordDoNotMatch: 'The password that you entered do not match!',

      read: 'Read',
      write: 'Write',
      share: 'Share',
      create: 'Create',

      extraInfo: 'Extra information',
      serviceDetail: `Service {{name}} detail`,
      taskExecutorDetail: 'Task executor detail',

      whitelistManagement: 'Whitelist management',
      exportAsExcel: 'Export Excel',
      importFromExcel: 'Import Excel',
      createEmail: 'Create email',
      deleteEmail: 'Delete email',
      editEmail: 'Edit email',
      deleteWhitelistEmailConfirmation:
        'Are you sure you want to delete this email from whitelist? This action cannot be undone.',

      importWhitelist: 'Import whitelist (Excel)',
      importSelectExcelFile: 'Excel file (.xlsx)',
      importOverwriteExistingEmails: 'Overwrite existing emails',
      importValidExcelFile: 'Please select a valid Excel file',
      importFileRequired: 'Please select a file to import',
      importFileTips:
        'File must contain a single header column named <code>email</code>.',

      chunkNum: 'Chunks',
      docNum: 'Documents',
      tokenNum: 'Tokens used',
      language: 'Language',
      createDate: 'Create date',
      updateDate: 'Update date',
      permission: 'Permission',

      agentTitle: 'Agent title',

      newRole: 'New role',
      addNewRole: 'Add new role',
      roleName: 'Role name',
      roleNameRequired: 'Role name is required',
      resources: 'Resources',

      editRoleDescription: 'Edit role description',
      deleteRole: 'Delete role',
      deleteRoleConfirmation:
        'Are you sure you want to delete this role? This action cannot be undone.',

      alive: 'Alive',
      timeout: 'Timeout',
      fail: 'Fail',
    },
    explore: {
      title: 'Launch',
      sessions: 'Conversation',
      newSession: 'New session',
      newSessionLabel: 'Start a new conversation',
      deleteSession: 'Delete session',
      searchSessions: 'Search sessions...',
      noSessionSelected: 'Please select a session or create a new one',
      noSessionsFound: 'No sessions found',
      createFirstSession: 'Create your first session',
      deleteSelectedConfirm:
        'Are you sure you want to delete {{count}} session(s)?',
      batchDeleteSessions: 'Delete sessions',
      beginParametersRequired:
        'This agent needs {{count}} parameters before it can run.',
      fillBeginParameters: 'Fill in',
      beginParameters: 'Parameters',
    },
  },
};
