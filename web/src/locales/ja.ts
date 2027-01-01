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
      selectPlaceholder: '選択してください',
      delete: '削除',
      deleteModalTitle: 'この項目を削除してよろしいですか？',
      ok: 'はい',
      cancel: 'いいえ',
      total: 'トータル',
      rename: 'リネーム',
      renameDescription: 'このアイテムの新しい名前を入力してください。',
      name: '名前',
      save: '保存',
      stop: '停止',
      resume: '再開',
      namePlaceholder: '名前を入力してください',
      nameSlashError: '名前に「/」は使えません',
      next: '次',
      create: '作成',
      createdAt: '作成日時',
      edit: '編集',
      configuration: '設定',
      upload: 'アップロード',
      english: '英語',
      portugueseBr: 'ポルトガル語 (ブラジル)',
      chinese: '中国語（簡体字）',
      traditionalChinese: '中国語（繁体字）',
      bulgarian: 'ブルガリア語',
      arabic: 'アラビア語',
      language: '言語',
      languageMessage: 'あなたの言語を入力してください！',
      languagePlaceholder: 'あなたの言語を選択してください',
      copy: 'コピー',
      copied: 'コピー済み',
      readOnly: '読み取り専用',
      comingSoon: '近日公開',
      download: 'ダウンロード',
      close: '閉じる',
      preview: 'プレビュー',
      documentPreview: {
        htmlTitle: 'HTMLドキュメントのプレビュー',
        emailHtmlTitle: 'メールHTMLのプレビュー',
        decodeFailed: 'ドキュメントの内容をデコードできませんでした',
        emailParseFallback:
          'このメールを解析できませんでした。代わりに元のソースを表示します。',
        from: '差出人',
        to: '宛先',
        cc: 'CC',
        date: '日付',
        noSubject: '（件名なし）',
        emptyEmailBody: '（本文がありません）',
        attachments: '添付ファイル（{{count}}）',
        unnamedAttachment: '名前のない添付ファイル',
      },
      move: '移動',
      warn: '警告',
      action: 'アクション',
      s: '秒',
      pleaseSelect: '選択してください',
      pleaseInput: '入力してください',
      modelUnavailable:
        '選択されたモデルは利用できません（削除されたか、権限がありません）。別のモデルを選択してください',
      submit: '送信',
      japanese: '日本語',
      owner: '所有者',
      confirm: '確認',
      back: '戻る',
      noResults: '結果が見つかりません',
      selectAll: 'すべて選択',
      deleteThem: '削除してもよろしいですか？',
      removeIt: '削除してもよろしいですか？',
      removeThem: 'これらを削除してもよろしいですか？',
      yes: 'はい',
      no: 'いいえ',
      top: '上位 {{top}} 件',
      descriptionPlaceholder: '説明を入力してください',
      descriptionMaxLength: '説明は{{max}}文字以内で入力してください',
      russian: 'ロシア語',
      indonesian: 'インドネシア語',
      indonesia: 'インドネシア語',
      spanish: 'スペイン語',
      vietnamese: 'ベトナム語',
      german: 'ドイツ語',
      french: 'フランス語',
      italian: 'イタリア語',
      turkish: 'トルコ語',
      dutch: 'オランダ語',
      slovak: 'スロバキア語',
      czech: 'チェコ語',
      viewMore: 'もっと見る',
      viewLess: '表示を減らす',
      clear: 'クリア',
      embedIntoSite: 'Webページに埋め込む',
      openInNewTab: '新しいタブで開く',
      previousPage: '前へ',
      nextPage: '次へ',
      previous: '前へ',
      add: '追加',
      remove: '削除',
      search: '検索',
      reset: 'リセット',
      noDataFound: 'データが見つかりません。',
      searchOrEnterToAdd: '検索するか、入力して追加',
      noData: 'データがありません',
      promptPlaceholder: '入力するか、「/」で変数をすばやく挿入してください。',

      mcp: {
        namePlaceholder: '例: My MCP server',
        nameRequired:
          '1〜64文字で、英数字、ハイフン、アンダースコアのみ使用できます。',
        urlPlaceholder: 'https://api.example.com/v1/mcp',
        tokenPlaceholder: '例: eyJhbGciOiJIUzI1Ni...',
      },

      selected: '選択済み',
      seeAll: 'すべて見る',
      bulkOperate: '一括操作',
      running: '実行中...',
    },

    login: {
      login: 'ログイン',
      signUp: 'サインアップ',
      loginDescription: 'お帰りなさい！またお会いできて嬉しいです。',
      registerDescription: 'ご登録ありがとうございます！',
      emailLabel: 'メールアドレス',
      emailPlaceholder: 'メールアドレスを入力してください',
      passwordLabel: 'パスワード',
      passwordPlaceholder: 'パスワードを入力してください',
      rememberMe: 'ログイン状態を保持する',
      signInTip: 'アカウントをお持ちでないですか？',
      signUpTip: 'すでにアカウントをお持ちですか？',
      nicknameLabel: 'ニックネーム',
      nicknamePlaceholder: 'ニックネームを入力してください',
      register: 'アカウント作成',
      continue: '続行',
      title: 'スマートアシスタントの構築を開始しましょう。',

      description:
        '無料でサインアップして、最先端のRAGテクノロジーを探索してください。ナレッジベースやAIを作成して、ビジネスを強化しましょう。',

      review: '500件以上のレビューより',
      loginTitle: 'アカウントにサインイン',
      signUpTitle: 'アカウントを作成',
      start: 'さっそく始めましょう',
      seeAll: 'すべて表示',
    },

    header: {
      knowledgeBase: 'ナレッジベース',
      chat: 'チャット',
      register: '登録',
      signin: 'ログイン',
      home: 'ホーム',
      setting: 'ユーザー設定',
      logout: 'ログアウト',
      fileManager: 'ファイル管理',
      flow: 'エージェント',
      search: '検索',
      skills: 'スキル',
      welcome: 'ようこそ',
      dataset: 'データセット',
      memories: 'メモリー',
      discord: 'Discord',
      github: 'GitHub',
      help: 'ヘルプ',
    },
    home: {
      banner: '注目のアップデート',
      slide: 'スライド {{number}}',
      recents: '最近使ったもの',
      noRecents: '最近のアプリケーションはありません',
      templates: 'テンプレート',
      loading: 'テンプレートを読み込み中...',
      noTemplates: '利用可能なテンプレートがありません',
    },
    sidebar: {
      context: 'コンテキスト',
      application: 'アプリケーション',
      studio: 'スタジオ',
      library: 'ライブラリ',
      integrations: '連携',
      team: 'チーム',
      mcp: 'MCP',
      theme: 'テーマ',
      darkTheme: 'ダークテーマ',
      lightTheme: 'ライトテーマ',
      systemTheme: 'システムテーマ',
      docs: 'ドキュメント',
      language: '言語',
      version: 'バージョン',
      collapseSidebar: 'サイドバーを折りたたむ',
      expandSidebar: 'サイドバーを展開',
    },

    knowledgeList: {
      welcome: 'お帰りなさい',
      description: '今日はどのナレッジベースを使用しますか？',
      createKnowledgeBase: 'ナレッジベースを作成',
      builtInTemplate: '組み込みテンプレート',
      ingestionPipeline: '取り込みパイプライン',
      name: '名前',
      namePlaceholder: '名前を入力してください',
      doc: 'ドキュメント',
      searchKnowledgePlaceholder: '検索',
      noMoreData: 'これですべてです。それ以上はありません。',
      parserRequired: 'チャンク方法は必須です',
      dataFlowRequired: 'データフローは必須です',
    },

    knowledgeDetails: {
      continueUpload: 'アップロードを続ける',
      uploadPipelineDeletedTitle: '解析パイプラインが利用できません',
      uploadPipelineDeletedContent:
        'このデータセットに設定されたパイプラインは削除されているか、公開バージョンがないため、アップロードしたファイルを自動で解析できません。データセット設定でパイプラインを再設定するか、今アップロードして各ファイルの解析を個別に設定してください。',
      reselectParser: '解析方法を再選択',
      goAddModel: 'モデルを追加',
      uploadMissingModelsTitle: '一部のファイルに必要なモデルがありません',
      fileModelMissing:
        '{{name}}（{{fileType}}）には {{model}} モデルの追加が必要です',
      missingModelAsr: '音声（ASR）',
      missingModelVision: 'ビジョン',
      uploadUnsupportedTypesTitle: '一部のファイルタイプは解析できません',
      fileTypeUnsupported:
        '{{name}}（{{fileType}}）：現在のパーサー設定では対応していません',
      fileTypeUnsupportedAutoSwitch:
        '{{name}}（{{fileType}}）：現在のパーサー設定では対応していません。組み込みの {{parser}} 設定に自動で切り替わります',
      fileTypeUnsupportedManualSwitch:
        '{{name}}（{{fileType}}）：現在のパーサー設定では対応していません。アップロード後に解析方法を手動で切り替えてください',
      fileTypeVideoUnsupported:
        '{{name}}（{{fileType}}）：動画ファイルはまだ解析できません',
      videoUnsupportedAfterUploadHint:
        'アップロードは続けられますが、動画ファイルはまだ解析できず、処理されません。',
      videoUnsupportedParseHint:
        '動画ファイルはまだ解析できません。このファイルを削除するか、対応形式に変換してください。',
      infoFields: {
        name: '名前',
        size: 'サイズ',
        type: 'タイプ',
        create_time: '作成日時',
        update_time: '更新日時',
      },
      reselectParserAfterUploadHint:
        'アップロードを続行すると、これらのファイルは対応する組み込み解析設定に自動的に切り替わります。',
      manualSwitchAfterUploadHint:
        'アップロードを続けてから、これらのファイルの解析方法を手動で切り替えてください。',
      mixedSwitchAfterUploadHint:
        'アップロードを続けてください。一部のファイルは対応する組み込み解析設定に自動で切り替わり、残りはアップロード後に手動で切り替えてください。',
      reselectParserToParseHint:
        '対象ファイルの解析方法を再選択してから、再度解析してください。',
      addModelAfterUploadHint:
        'アップロードを続けてから、これらのファイルを解析するために必要なモデルを追加してください。',
      addModelToParseHint: '必要なモデルを追加してから、再度解析してください。',
      parseBlockedTitle: '解析できません',
      parseBlockedPartialTitle: '一部のファイルは解析できません',
      parseValidFiles: '有効なファイルを解析',
      parseValidFilesNote: '{{count}} 件の有効なファイルが解析されます。',
      dataset: 'データセット',
      testing: '検索',
      files: 'ファイル',
      name: '名前',
      namePlaceholder: '名前を入力してください',
      doc: 'ドキュメント',
      datasetDescription: '😉 パースが成功すると、質問と回答が可能になります。',
      addFile: 'ファイルを追加',
      searchFiles: 'ファイルを検索',
      localFiles: 'ローカルファイル',
      emptyFiles: '空のファイルを作成',
      webCrawl: 'ウェブクロール',
      chunkNumber: 'チャンク数',
      uploadDate: 'アップロード日',
      parsingMode: '解析モード',
      enabled: '有効',
      disabled: '無効',
      enabledStatus: '有効',
      disabledStatus: '無効',
      info: '情報',
      viewError: 'エラーを表示',
      action: 'アクション',
      parsingStatus: 'パースステータス',

      parsingStatusTip:
        'ドキュメントの解析時間はさまざまな要因によって異なります。Knowledge Graph、RAPTOR、自動質問抽出、自動キーワード抽出などの機能を有効にすると、処理時間が大幅に増加します。進行バーが止まった場合は、次の2つのFAQをご参照ください: https://ragflow.io/docs/dev/faq#why-does-my-document-parsing-stall-at-under-one-percent.',

      processBeginAt: 'プロセス開始時刻',
      processDuration: '処理時間',
      progressMsg: '進行状況メッセージ',

      testingDescription:
        'この場所での変更は自動的に保存されないため、注意してください。ここでデフォルト設定を調整した場合、たとえばキーワードの類似度重みなど、チャットアシスタンの設定またはリコール演算子の設定場所で関連する設定を必ず同期して更新してください。',

      similarityThreshold: '類似度しきい値',

      similarityThresholdTip:
        'RAGFlowは検索時に、重み付けされたキーワード類似度と重み付けされたベクトルコサイン類似度の組み合わせ、またはリランカーモデルが選択されている場合は、重み付けされたキーワード類似度と重み付けされたリランキングスコアの組み合わせを使用します。このパラメーターは、ユーザークエリとチャンク間の類似度のしきい値を設定します。類似度スコアがこのしきい値を下回るチャンクは結果から除外されます。デフォルトでは、しきい値は20に設定されています。つまり、ハイブリッド類似度スコアが20以上のチャンクのみが検索されます。ベクトル類似度の重みが0に設定されている場合、このしきい値は適用されません。',

      vectorSimilarityWeight: 'ベクトル類似度の重み',

      vectorSimilarityWeightTip:
        '総合類似度スコアにおけるベクトル類似度の重みを設定します。この重みは、ベクトルコサイン類似度またはリランキングスコアとともに使用されます。2つの重みの合計は1.0でなければなりません。',

      testText: 'テストテキスト',
      testTextPlaceholder: '質問を入力してください',
      testIntegerValidation: '整数を入力してください',
      testingLabel: 'テスト',
      similarity: 'ハイブリッド類似度',
      termSimilarity: '用語類似度',
      vectorSimilarity: 'ベクトル類似度',
      hits: 'ヒット',
      view: '表示',
      filesSelected: '選択されたファイル',
      upload: 'アップロード',
      run: '解析する',
      runningStatus0: '未解決',
      runningStatus1: 'パース中',
      runningStatus2: 'キャンセル',
      runningStatus3: '成功',
      runningStatus4: '失敗',
      runningStatusQueued: '待機中',
      cancelParsingTasks: '解析タスクをキャンセル',
      filesParsing: '{{count}} 件のファイルを解析中',
      filesPending: '{{count}} 件のファイルが保留中',
      cancelParsingConfirmTitle: '解析をキャンセル',
      cancelParsingConfirm:
        '現在解析中の {{count}} 件のファイルの解析をキャンセルしますか？',
      cancelPendingConfirm:
        '保留中の {{count}} 件のファイルを解析キューから削除しますか？',
      cancelTasksSuccess: '{{count}} 件の解析タスクをキャンセルしました',
      pageRanges: 'ページ範囲',

      pageRangesTip:
        '解析されるページの範囲を設定します。この範囲外のページは処理されません。',

      fromPlaceholder: '開始',
      fromMessage: '開始ページ番号が不足しています',
      toPlaceholder: '終了',
      toMessage: '終了ページ番号が不足しています（除外）',
      pageRangeFromInvalid: '開始ページは0より大きい整数でなければなりません',
      pageRangeToInvalid:
        '終了ページは開始ページ以上の整数でなければなりません',
      layoutRecognize: 'レイアウト認識',

      layoutRecognizeTip:
        'レイアウト分析のためにビジュアルモデルを使用し、文書の構造を理解しやすくします。詳細については、https://ragflow.io/docs/dataset_configuration#document-parsing-configuration をご覧ください。',

      addPage: 'ページを追加',
      greaterThan: '現在の値は終了ページより大きくなければなりません',

      greaterThanPrevious:
        '現在の値は前の終了ページより大きくなければなりません',

      selectFiles: 'ファイルを選択',
      changeSpecificCategory: '特定のカテゴリを変更',
      uploadTitle: 'クリックまたはドラッグしてファイルをアップロード',

      uploadDescription:
        '単一または一括アップロードに対応。企業データや禁止されたファイルのアップロードは禁止されています。',

      chunk: 'チャンク',
      bulk: '一括',
      cancel: 'キャンセル',
      rerankModel: 'リランキングモデル',
      rerankPlaceholder: '選択してください',
      rerankTip: `任意です。空欄の場合、RAGFlowは加重キーワード類似度と加重ベクトルコサイン類似度の組み合わせを使用します。リランキングモデルが選択された場合は、加重リランキングスコアが加重ベクトルコサイン類似度に代わります。リランキングモデルを使用すると、システムの応答時間が大幅に増加することにご注意ください。`,
      topK: 'トップK',
      topKTip: `Rerank modelと一緒に使用する場合、この設定は指定されたreranking modelに送信するテキストのチャンク数を定義します。`,
      delimiter: `テキストセグメンテーションの区切り文字`,

      delimiterTip:
        'デリミタやセパレータは、一つまたは複数の特殊文字で構成できます。複数の文字の場合、バッククォート(``)で囲むようにしてください。たとえば、デリミタを次のように設定した場合: \\n ## ;、テキストは行末、ダブルハッシュ記号(##)、およびセミコロンで分割されます。デリミタを設定する前に、テキストのセグメンテーションとチャンキングのメカニズムを理解していることを確認してください。',

      autoKeywords: '自動キーワード',
      autoKeywordsTip: `各チャンクに含まれるキーワードのランキングを向上させるために、自動的にN個のキーワードを抽出します。「システムモデル設定」で指定されたチャットモデルによって追加のトークンが消費されることに注意してください。チャンクリストから追加されたキーワードを確認または更新することができます。詳細は https://ragflow.io/docs/dataset_configuration#content-enhancement-configuration をご覧ください。`,
      autoQuestions: '自動質問',
      autoQuestionsTip: `ランキングスコアを向上させるために、「システムモデル設定」で定義されたチャットモデルを使用して、ナレッジベースのチャンクごとにN個の質問を抽出します。 これにより、追加のトークンが消費されることに注意してください。 結果はチャンクリストで表示および編集できます。 質問抽出エラーはチャンク処理をブロックしません。空の結果が元のチャンクに追加されます。詳細は https://ragflow.io/docs/dataset_configuration#content-enhancement-configuration をご覧ください。`,
      autoTags: '自動タグ',

      metadata: {
        fields: 'フィールド',
        selectFiles: '{{count}} 件のファイルを選択しました',
        fieldNameInvalid:
          'フィールド名には英字とアンダースコアのみ使用できます。',
        builtIn: '組み込み',
        generation: '生成',
        toMetadataSetting: '生成設定',
        toMetadataSettingTip: '自動メタデータは「設定」で構成してください。',
        descriptionTip:
          'このフィールドの値をLLMが抽出する際の手がかりとなる説明や例を入力してください。空欄の場合は、フィールド名が使用されます。',
        restrictDefinedValuesTip:
          '列挙モード: LLMの抽出結果を事前定義した値のみに制限します。以下で値を定義してください。',
        valueExists:
          '値は既に存在します。重複をマージし、関連するすべてのファイルを統合してよろしいですか？',
        fieldNameExists:
          'フィールド名は既に存在します。重複をマージし、関連するすべてのファイルを統合してよろしいですか？',
        valueSingleExists:
          '値は既に存在します。重複をマージしてよろしいですか？',
        fieldSingleNameExists:
          'フィールド名は既に存在します。重複をマージしてよろしいですか？',
        fieldExists: 'フィールドは既に存在します。',
        fieldSetting: 'フィールド設定',
        changesAffectNewParses: '変更は新規のパース処理にのみ反映されます。',
        restrictDefinedValues: '定義済みの値に制限',
        metadataGenerationSettings: 'メタデータ生成設定',
        manageMetadata: 'メタデータを管理',
        metadata: 'メタデータ',
        values: '値',
        value: '値',
        action: '操作',
        field: 'フィールド',
        type: 'タイプ',
        description: '説明',
        fieldName: 'フィールド名',
        editMetadata: 'メタデータを編集',
        addMetadata: 'メタデータを追加',
        deleteWarn: 'この{{field}}は、関連するすべてのファイルから削除されます',
        deleteManageFieldAllWarn:
          'このフィールドおよび対応するすべての値が、関連するすべてのファイルから削除されます。',
        deleteManageValueAllWarn:
          'この値は、関連するすべてのファイルから削除されます。',
        deleteManageFieldSingleWarn:
          'このフィールドおよび対応するすべての値が、このファイルから削除されます。',
        deleteManageValueSingleWarn: 'この値は、このファイルから削除されます。',
        deleteSettingFieldWarn:
          'このフィールドは削除されますが、既存のメタデータには影響しません。',
        deleteSettingValueWarn:
          'この値は削除されますが、既存のメタデータには影響しません。',
      },

      redoAll: '既存のチャンクをクリア',
      applyAutoMetadataSettings: 'グローバルの自動メタデータ設定を適用',
      parseFileTip: 'パースしてもよろしいですか？',
      clearChunksReparseTip: 'チャンクをクリアして再解析しますか？',
      parserConfigReparseTip:
        '既存のチャンクは以前のパーサー設定で生成されています。クリアして、保存済みの設定でこのドキュメントを再解析しますか？',
      parseFile: 'ファイルをパース',
      emptyMetadata: 'メタデータなし',
      metadataField: 'メタデータフィールド',
      systemAttribute: 'システム属性',
      localUpload: 'ローカルアップロード',
      fileSize: 'ファイルサイズ',
      fileType: 'ファイルタイプ',
      uploadedBy: 'アップロード者',
      notGenerated: '未生成',
      generatedOn: '生成日時: ',
      subbarFiles: 'ファイル',
      generateKnowledgeGraph:
        'このデータセット内のすべてのドキュメントからエンティティと関係性を抽出します。処理には時間がかかる場合があります。',
      generateRaptor:
        'ドキュメントチャンクの再帰的なクラスタリングと要約を行い、階層的なツリー構造を構築します。これにより、長文ドキュメントに対してより文脈を考慮した検索が可能になります。',
      generateArtifact:
        'ナレッジコンパイルテンプレートが設定されたすべてのドキュメントから、アーティファクトページ（エンティティ/コンセプト/トピックのwiki）を作成します。実行のたびに、新規追加されたチャンクのみが処理されます。',
      generateToSkills:
        'このデータセットから階層的なスキルツリーを構築し、生成されたスキルページを検索・再利用のために保存します。',
      raptor: 'RAPTOR',
      artifact: 'アーティファクト',
      toSkills: 'スキルへ',
      processingType: '処理タイプ',
      dataPipeline: '取り込みパイプラインを切り替え、または設定します。',
      dataPipelineTitle: '取り込みパイプライン',
      operations: '操作',
      taskId: 'タスクID',
      duration: '所要時間',
      details: '詳細',
      status: 'ステータス',
      task: 'タスク',
      startDate: '開始日',
      source: 'ソース',
      fileName: 'ファイル名',
      datasetLogs: 'データセット',
      datasourceLogs: 'データソース',
      fileLogs: 'ファイル',
      overview: 'ログ',
      success: '成功',
      failed: '失敗',
      completed: '完了',
      datasetLog: 'データセットログ',
      ingestionProgress: {
        status: 'ステータス',
        parsing: '解析中',
        completed: '完了',
        failed: '失敗',
        stopped: '停止',
        totalDuration: '合計時間',
        chunks: 'チャンク',
        currentStage: '現在のステージ',
        progress: '進捗',
        elapsed: '経過時間',
        updatedAt: '更新日時',
        unavailable:
          '進捗情報は一時的に利用できません。完全なログを参照してください。',
        detailUnavailable: '詳細な進捗は一時的に利用できません',
        viewFullLog: '完全なログを表示',
        loadingEarlierEvents: '過去のイベントを読み込み中…',
        units: {
          'page:parse': 'ページ解析',
          'chunk:final': 'テキスト分割',
          'chunk:keywords': 'キーワード抽出',
          'chunk:tags': 'タグ抽出',
          'chunk:resume': 'チェックポイント復旧',
          'chunk:remaining': '情報補完',
          'image:crop': '画像トリミング',
          'chunk:embed': '埋め込み',
          'chunk:claim': '主張抽出',
          'batch:generate': 'バッチ生成',
          'batch:embed': 'バッチ埋め込み',
          'batch:map': 'バッチマッピング',
          'job:plan': 'ジョブ計画',
          'page:refine': 'ページ調整',
          'row:dedup': '行の重複排除',
        },
      },
      created: '作成',
      learnMore: '組み込みパイプラインの概要',
      builtInParserDetails: '組み込みパーサーの詳細',
      general: '全般',
      chunkMethodTab: 'チャンク方法',
      testResults: '結果',
      testSetting: '設定',
      retrievalTesting: '検索',
      retrievalTestingDescription:
        '検索を実行し、RAGFlowがLLMに必要な内容を正しく取得できるかを確認します。',
      Parse: 'パース',
      knowledgeGraph: 'ナレッジグラフ',
      compilation: 'コンパイル',
      noTestResultsForRuned:
        '関連する結果が見つかりませんでした。クエリまたはパラメータを調整してください。',
      noTestResultsForNotRuned:
        'まだテストが実行されていません。結果はここに表示されます。',
      keywordSimilarityWeight: 'キーワード類似度の重み',
      keywordSimilarityWeightTip:
        '総合類似度スコアにおけるキーワード類似度の重みを設定します。ベクトル類似度とキーワード類似度の重みの合計は1.0でなければなりません。',
      close: '閉じる',
      enableChildrenDelimiter: '子チャンクを検索に使用する',
      childrenDelimiter: 'テキストの区切り文字',
      childrenDelimiterTip:
        '区切り文字（デリミタ）は、1つまたは複数の特殊文字で構成できます。複数文字の場合は、バッククォート( ``)で囲んでください。例えば、区切り文字を \\n`##`; のように設定すると、テキストは改行、二重ハッシュ記号（##）、セミコロンの位置で分割されます。',
      delimiterPreviewLabel: '分割位置：',
      delimiterPreviewEmpty:
        '区切りなし — テキストはサイズのみでチャンクされます。',
      delimiterPreviewCount: '（{{count}}）',
      redo: '既存の{{chunkNum}}件のチャンクをクリアしますか？',
      setMetaData: 'メタデータを設定',
      pleaseInputJson: 'JSONを入力してください',
      documentMetaTips:
        '<p>メタデータはJson形式です（検索対象にはなりません）。このドキュメントのチャンクがプロンプトに含まれる場合、メタデータもプロンプトに追加されます。</p>\n<p>例:</p>\n<b>メタデータ:</b><br>\n<code>\n  {\n      "Author": "Alex Dowson",\n      "Date": "2024-11-12"\n  }\n</code><br>\n<b>プロンプトは次のようになります:</b><br>\n<p>Document: the_name_of_document</p>\n<p>Author: Alex Dowson</p>\n<p>Date: 2024-11-12</p>\n<p>関連する断片は以下の通りです:</p>\n<ul>\n<li>  ここにチャンクの内容が入ります…</li>\n<li>  ここにチャンクの内容が入ります…</li>\n</ul>\n',
      metaData: 'メタデータ',
      deleteDocumentConfirmContent:
        'このドキュメントはナレッジグラフに関連付けられています。削除すると、関連するノードおよび関係性の情報も削除されますが、グラフはすぐには更新されません。グラフの更新は、ナレッジグラフ抽出タスクを伴う新規ドキュメントのパース処理中に実行されます。',
      plainText: 'General',
      reRankModelWaring: '再ランクモデルの処理には非常に時間がかかります。',
    },

    knowledgeConfiguration: {
      builtInSuffix: ' (built in)',
      builtInBadge: '組み込み',
      builtInPipelines: '組み込みパイプライン',
      parserSelectPlaceholder: 'パーサーを選択',
      parserOptionUnavailable: '利用不可',
      parserOptionUnavailableMessage:
        '選択されたパーサーまたはパイプラインのバージョンは既に利用できません。再度選択してください。',
      imageTableContextWindow: '画像・表コンテキストウィンドウ',

      imageTableContextWindowTip:
        '画像と表の上下のテキストをNトークン取得し、より豊かな背景コンテキストを提供します。',
      tableContextWindow: '表のコンテキストウィンドウ',
      tableContextWindowTip:
        '表の上下にあるテキストをNトークン分取り込み、より豊かな背景コンテキストを提供します。',
      imageContextWindow: '画像のコンテキストウィンドウ',
      imageContextWindowTip:
        '画像の上下にあるテキストをNトークン分取り込み、より豊かな背景コンテキストを提供します。',

      titleDescription:
        'ナレッジベースの設定、特にチャンク方法をここで更新してください。',

      name: 'ナレッジベース名',
      photo: 'ナレッジベース写真',
      photoTip: '4 MB までの画像をアップロードできます。す',
      description: '説明',
      language: '言語',
      languageMessage: '言語を入力してください',
      languagePlaceholder: '言語を選択してください',
      permissions: '権限',
      embeddingModel: '埋め込みモデル',
      chunkTokenNumber: '推奨チャンクサイズ',
      chunkTokenNumberMessage: 'チャンクトークン数は必須です',

      embeddingModelTip:
        'ナレッジベースで使用されるデフォルトの埋め込みモデルです。ナレッジベースにチャンクが作成された後に埋め込みモデルを変更する場合、システムは互換性チェックのためにいくつかのチャンクをランダムに抽出し、新しい埋め込みモデルで再エンコードして新旧ベクトルのコサイン類似度を計算します。サンプルの平均類似度が ≥ 0.9 の場合のみ切り替えできます。平均類似度が 0.9 未満の場合は、変更する前にナレッジベース内のすべてのチャンクを削除する必要があります。',

      permissionsTip:
        '「チーム」に設定すると、全てのチームメンバーがナレッジベースを管理できます。',

      chunkTokenNumberTip:
        'チャンクのトークンしきい値を設定します。このしきい値を下回る段落は、次の段落と結合され、しきい値を超えた時点でチャンクが作成されます。新しいチャンクは、デリミタが検出されるまで作成されません。このしきい値が超過されていてもです。',

      upload: 'アップロード',
      english: '英語',
      chinese: '中国語',
      embeddingModelPlaceholder: '埋め込みモデルを選択してください',
      checkingEmbedding: '埋め込みモデルの互換性を確認中…',
      chunkMethodPlaceholder: 'チャンク方法を選択してください',
      save: '保存',
      me: '自分のみ',
      team: 'チーム',
      cancel: 'キャンセル',
      methodTitle: 'チャンク方法の説明',
      methodExamples: '例',

      methodExamplesDescription:
        '理解を深めるために、関連するスクリーンショットを参考として提供しております。',

      dialogueExamplesTitle: '会話の例',
      methodEmpty: 'ナレッジベースカテゴリの視覚的説明がここに表示されます',
      imageLoadFailed: '画像を読み込めませんでした',

      audio: `<p>対応ファイル形式は <b>WAV、MP3、AAC、FLAC、OGG</b> およびその他の一般的な音声形式です。</p>
<p>この方法は、音声認識モデルを使用して音声ファイルをテキストに文字起こしします。</p>`,
      email: `<p>対応ファイル形式は <b>EML</b> と <b>MSG</b> です。</p>
<p>この方法はメールファイルを解析し、ヘッダーフィールド（差出人、宛先、CC、件名、日付など）、本文、添付ファイルを抽出します。</p>`,
      knowledgeCompiler: `<p>このパイプラインはファイルを解析・チャンク化した後、Knowledge Compiler コンポーネントを通じてチャンクを構造化ナレッジユニット（ナレッジグラフ、Wiki、RAPTOR、マインドマップ、データセットナビゲーション）にコンパイルします。</p>
<p>コンパイルされたナレッジユニットはチャンクとしてチャンクストリームにマージされて出力されるため、チャンク化されたドキュメントの上に検索可能なナレッジレイヤーを構築するのに最適です。</p>`,
      book: `<p>対応ファイル形式は<b>DOCX</b>, <b>PDF</b>, <b>TXT</b>です。</p><p>
      PDF形式の書籍では、解析時間を短縮するため、<i>ページ範囲</i>を設定してください。</p>`,

      laws: `<p>対応ファイル形式は<b>DOCX</b>, <b>PDF</b>, <b>TXT</b>です。</p><p>
      法律文書は厳格な書式に従っています。分割ポイントを識別するためにテキストの特徴を使用します。
      </p><p>
      'ARTICLE'に一致する粒度でチャンクが作成され、上位レベルのテキストがすべてチャンクに含まれます。
      </p>`,

      manual: `<p>対応するのは<b>PDF</b>のみです。</p><p>
      マニュアルは階層的なセクション構造を持つと仮定され、最下位のセクションタイトルを基にチャンク分割を行います。そのため、同じセクション内の図表は分割されませんが、大きなチャンクサイズになる可能性があります。
      </p>`,

      naive: `<p>対応ファイル形式は<b>MD, MDX, DOCX, XLSX, XLS (Excel 97-2003), PPT, PDF, TXT, JPEG, JPG, PNG, TIF, GIF, CSV, JSON, EML, HTML</b>です。</p>
      <p>この方法では、'ナイーブ'な方法でファイルを分割します：</p>
      <p>
      <li>視覚認識モデルを使用してテキストを小さなセグメントに分割します。</li>
      <li>次に、隣接するセグメントを結合し、設定された'チャンクトークン数'のしきい値を超えるとチャンクが作成されます。</li></p>`,

      paper: `<p><b>PDF</b>形式のみ対応しています。</p><p>
      論文はセクション単位で分割されます（例：abstract, 1.1, 1.2）。</p><p>
      この方法により、LLMは論文を効果的に要約し、包括的で理解しやすい応答を提供できます。
      ただし、AI会話のコンテキストが増加し、計算コストが増加します。そのため、会話中は「<b>topN</b>」の値を小さくすることを検討してください。</p>`,

      presentation: `<p>対応ファイル形式は<b>PDF</b>, <b>PPTX</b>です。</p><p>
      スライドの各ページはチャンクとして扱われ、そのサムネイル画像が保存されます。</p><p>
      <i>このチャンク方法はすべてのPPTファイルに自動的に適用されるため、手動で指定する必要はありません。</i></p>`,

      qa: `
      <p>
      このチャンク方法は<b>XLSX</b>および<b>CSV/TXT</b>ファイル形式をサポートします。
    </p>
    <li>
      <b>XLSX</b>形式のファイルには、ヘッダーのない2つの
      列が必要です： 1つは質問の列でもう1つは回答の列です
      （質問列が先行）。複数のシートも可能です。

    </li>
    <li>
     <b>CSV/TXT</b>形式のファイルは、TABで区切られたUTF-8エンコードである必要があります。
    </li>
    <p>
      <i>
          上記のルールに従わないテキスト行は無視され、
          各Q&Aのペアは独立したチャンクとして扱われます。
      </i>
    </p>
      `,

      resume: `<p>対応ファイル形式は<b>DOCX</b>, <b>PDF</b>, <b>TXT</b>です。
      </p><p>
      さまざまな形式の履歴書を解析し、構造化データとして整理してリクルーターの候補者検索を支援します。
      </p>
      `,

      table: `<p>対応ファイル形式は<b>XLSX</b>および<b>CSV/TXT</b>です。</p><p>
      いくつかの前提条件とヒントはこちらです：
      <ul>
    <li>CSVまたはTXTファイルの場合、列間の区切り文字は<b>TAB</b>である必要があります。</li>
    <li>最初の行は列ヘッダーである必要があります。</li>
    <li>列ヘッダーは、LLMの理解を助ける意味のある用語でなければなりません。
    同義語をスラッシュ<i>'/'</i>で並べて表示し、値を括弧で列挙するのは良い練習です。例：<i>'性別/ジェンダー（男性、女性）'</i></p>
    ヘッダーの例はこちらです：<ol>
        <li>供給者/ベンダー<b>'TAB'</b>色（黄色、青、茶色）<b>'TAB'</b>性別/ジェンダー（男性、女性）<b>'TAB'</b>サイズ（M、L、XL、XXL）</li>
        </ol>
        </p>
    </li>
    <li>テーブルの各行はチャンクとして扱われます。</li>
    </ul>`,

      picture: `
    <p>画像ファイルが対応しています。動画対応は近日公開予定です。</p><p>
    この方法ではOCRモデルを使用して画像からテキストを抽出します。
    </p><p>
    OCRモデルで抽出されたテキストが不十分と見なされた場合、指定された視覚LLMが画像の説明を提供します。
    </p>`,

      one: `
    <p>対応ファイル形式は<b>DOCX, EXCEL, PDF, TXT</b>です。
    </p><p>
    この方法では、ドキュメント全体を1つのチャンクとして扱います。
    </p><p>
    LLMがその量のコンテキスト長を処理できる場合に、ドキュメント全体を要約する必要があるときに適用されます。
    </p>`,

      knowledgeGraph: `<p>対応ファイル形式は<b>DOCX, EXCEL, PPT, IMAGE, PDF, TXT, MD, JSON, EML</b>です。

<p>このアプローチでは、ファイルを'ナイーブ'/'一般'メソッドを使用してチャンクに分割します。ドキュメントをセグメントに分割し、隣接するセグメントを結合してトークン数が'チャンクトークン数'で指定されたしきい値を超えるまで続け、その時点でチャンクが作成されます。</p>
<p>その後、チャンクはLLMに入力され、ナレッジグラフとマインドマップのエンティティと関係を抽出します。</p>
<p><b>エンティティタイプ</b>を設定することを忘れないでください。</p>`,

      useRaptor: 'RAPTORを使用して検索を強化',

      useRaptorTip:
        'マルチホップ質問応答タスクでRAPTORを有効にしてください。詳細は https://ragflow.io/docs/knowledge_compilation/built_in_templates_and_dedicated_configuration#tree をご覧ください。',

      prompt: 'プロンプト',

      promptTip:
        'LLMのタスクを説明し、どのように応答すべきかを指定し、他のさまざまな要件を概説するためにシステムプロンプトを使用します。システムプロンプトは、LLMのさまざまなデータ入力として機能するキー（変数）と共に使用されることがよくあります。使用するキーを表示するには、スラッシュ `/` または (x) ボタンを使用します。',

      promptMessage: 'プロンプトは必須です',

      promptText: `以下の段落を要約してください。数字には注意し、事実を捏造しないでください。段落は以下の通りです：
      {cluster_content}
上記が要約する内容です。`,

      maxToken: '最大トークン数',
      maxTokenTip: '生成された要約チャンクごとの最大トークン数。',
      maxTokenMessage: '最大トークン数は必須です',
      threshold: 'しきい値',

      thresholdTip:
        'RAPTORでは、チャンクは意味的な類似性によってクラスタリングされます。しきい値パラメータは、チャンクをまとめるために必要な最小限の類似度を設定します。しきい値が高いほど各クラスタ内のチャンク数は少なくなり、しきい値が低いほど多くのチャンクが1つのクラスタに含まれます。',

      thresholdMessage: 'しきい値は必須です',
      maxCluster: '最大クラスター数',
      maxClusterTip: '作成するクラスタの最大数。',
      maxClusterMessage: '最大クラスター数は必須です',
      randomSeed: 'ランダムシード',
      randomSeedMessage: 'ランダムシードは必須です',
      entityTypes: 'エンティティタイプ',
      pageRank: 'ページランク',
      pageRankTip: `検索時に特定の知識ベースにより高いPageRankスコアを割り当てることができます。対応するスコアは、これらの知識ベースから取得されたチャンクのハイブリッド類似度スコアに加算され、ランキングが向上します。詳細については、https://ragflow.io/docs/dataset_configuration#basic-information を参照してください。`,
      paddleocrOptions: 'PaddleOCRオプション',
      paddleocrApiUrl: 'PaddleOCR API URL',
      paddleocrApiUrlTip: 'PaddleOCRサービスのAPIエンドポイントURL',
      paddleocrApiUrlPlaceholder: '例: https://paddleocr-server.com/api',
      paddleocrAccessToken: 'AI Studioアクセストークン',
      paddleocrAccessTokenTip: 'PaddleOCR APIのアクセストークン',
      paddleocrAccessTokenPlaceholder: 'AI Studioトークン',
      paddleocrAlgorithm: 'PaddleOCRアルゴリズム',
      paddleocrAlgorithmTip: 'PaddleOCR解析に使用するアルゴリズム',
      paddleocrSelectAlgorithm: 'アルゴリズムを選択',
      paddleocrModelNamePlaceholder: '例: paddleocr-from-env-1',
      randomSeedTip:
        'シードとは、擬似乱数アルゴリズムの起点となる値で、複数回の実行間で同じ出力の再現性を保証します。',
      datasetDescription: 'データセットの説明を入力してください',
      overlappedPercentTip: '隣接する2つのチャンク間の重複率です。',
      globalIndexModelTip:
        '自動メタデータ、自動キーワード、自動質問の生成に使用されます。モデルの性能が生成品質に影響します。',
      globalIndexModel: 'インデックスモデル',
      settings: '設定',
      autoMetadataTip:
        'メタデータを自動生成します。パース時に新規ファイルへ適用されます。既存ファイルを更新するには再パースが必要です（チャンクは保持されます）。「設定」で指定されたインデックスモデルにより、追加のトークンが消費される点にご注意ください。',
      autoMetadata: '自動メタデータ',
      mineruOptions: 'MinerUオプション',
      mineruParseMethod: 'パース方法',
      mineruParseMethodTip:
        'PDFのパース方法: auto（自動検出）、txt（テキスト抽出）、ocr（光学文字認識）',
      mineruFormulaEnable: '数式認識',
      mineruFormulaEnableTip:
        '数式認識を有効にします。注: キリル文字のドキュメントでは正しく動作しない場合があります。',
      mineruTableEnable: '表認識',
      mineruTableEnableTip: '表の認識と抽出を有効にします。',
      overlappedPercent: '重複率（%）',
      generationScopeTip:
        'RAPTORをデータセット全体で生成するか、単一のファイルで生成するかを指定します。',
      scopeDataset: 'データセット',
      generationScope: '生成範囲',
      scopeSingleFile: '単一ファイル',
      autoParse: '自動パース',
      rebuildTip:
        'リンクされたデータソースからファイルを再ダウンロードし、再度パースします。',
      baseInfo: '基本情報',
      globalIndex: 'グローバルインデックス',
      dataSource: 'データソース',
      linkSourceSetTip: 'このデータセットとのデータソース連携を管理します',
      linkDataSource: 'データソースを連携',
      deleteGenerateModalContent:
        "\n        <p>生成された<strong class='text-text-primary'>{{type}}</strong>の結果を削除すると、\n        このデータセットから派生したすべてのエンティティと関係性が削除されます。\n        元のファイルはそのまま残ります。<p>\n        <br/>\n        続行しますか？\n      ",
      extractRaptor: 'RAPTORを抽出',
      extractKnowledgeGraph: 'ナレッジグラフを抽出',
      filterPlaceholder: 'フィルタを入力してください',
      fileFilterTip: '',
      fileFilter: 'ファイルフィルタ',
      setDefaultTip: '',
      setDefault: 'デフォルトに設定',
      editLinkDataPipeline: '取り込みパイプラインを編集',
      linkPipelineSetTip:
        'このデータセットとの取り込みパイプライン連携を管理します',
      default: 'デフォルト',
      dataPipeline: '取り込みパイプラインを切り替え、または設定します。',
      linkDataPipeline: '取り込みパイプラインを連携',
      enableAutoGenerate: '自動生成を有効化',
      teamPlaceholder: 'チームを選択してください。',
      dataFlowPlaceholder: 'パイプラインを選択してください。',
      buildItFromScratch: '最初から構築',
      dataFlow: 'パイプライン',
      parsingMode: '解析モード',
      manualSetup: 'パイプライン',
      builtIn: '組み込み',
      applyParserSettingsTitle:
        'パーサー設定を既存のファイルにも適用しますか？',
      parserSettingsChangeWarning:
        '更新されたパーサー設定は、デフォルトでは新しくアップロードされたファイルにのみ適用されます。「はい」を選ぶと、このデータセット内のすべての既存ファイルにも適用され、ファイル個別のパーサー設定は置き換えられます。変更を内容に反映するには、それらのファイルを手動で再解析する必要があります。「いいえ」を選ぶと、既存ファイルの設定は変更されません。',
      parserSettingsApplied:
        'パーサー設定を適用しました。内容を更新するにはファイルを手動で再解析してください。',
      parserSettingsApplyFailed:
        'データセット設定は保存されましたが、既存のファイルは更新されませんでした。「はい」を選んで再試行してください。',
      noConfigChunkerHint:
        '組み込みの {{name}} パーサーはチャンクを自動で処理するため、追加の設定は不要です。',
      portugueseBr: 'ポルトガル語（ブラジル）',
      tableColumnMode: '列モード',
      tableColumnModeAuto: '自動',
      tableColumnModeManual: '手動',
      tableColumnModeAutoDescription:
        'すべての列がチャンクテキストに含まれ、メタデータとしても保存されます（RAGFlowのデフォルト）。',
      tableColumnRoles: '列の役割',
      tableColumnRolesTip:
        '各列を、チャンクテキストに含める（ベクトル検索・全文検索の対象になります）、メタデータのみに含める（フィルタ可能）、または両方に含めるかを選択します。変更は新規のパース処理に適用されます。既存ドキュメントに反映するには再パースが必要です。',
      tableColumnRoleIndexing: 'インデックス化',
      tableColumnRoleMetadata: 'メタデータ',
      tableColumnRoleBoth: '両方',
      tableColumnRolesEmpty:
        '列の役割を設定するには、CSVまたはExcelファイルをアップロードしてパースしてください。',
      tableColumnRolesReparseTip:
        '新しい列の役割を反映するには、既存ドキュメントを再パースしてください。',

      parserLabel: {
        naive: 'General',
        general: 'General',
        qa: 'Q&A',
        resume: '履歴書',
        manual: 'マニュアル',
        table: 'テーブル',
        paper: '論文',
        book: '書籍',
        laws: '法律',
        presentation: 'プレゼンテーション',
        picture: '画像',
        one: '単一',
        audio: '音声',
        email: 'メール',
        tag: 'タグ',
      },

      tag: '<p>「タグ」チャンク方法を使用するデータセットは、タグセットとして機能します。他のデータセットはこれを使って自身のチャンクにタグ付けを行い、これらのデータセットへのクエリもこのタグセットを使ってタグ付けされます。</p>\n<p>タグセットは、Retrieval-Augmented Generation（RAG）プロセスに直接関与すること<b>はありません</b>。</p>\n<p>このデータセット内の各チャンクは、独立した説明・タグのペアです。</p>\n<p>対応ファイル形式は<b>XLSX</b>および<b>CSV/TXT</b>です:</p>\n<p>ファイルが<b>XLSX</b>形式の場合、ヘッダーなしの2列（タグの説明列とタグ名列）で構成し、説明列がタグ列より前に来るようにしてください。列が適切に構成されていれば、複数シートも使用できます。</p>\n<p>ファイルが<b>CSV/TXT</b>形式の場合、UTF-8でエンコードし、説明とタグの区切りにTABを使用する必要があります。</p>\n<p>タグ列では、タグの区切りに<b>カンマ</b>を使用します。</p>\n<i>上記のルールに従わない行は無視されます。</i>\n',
      clusteringMethod: 'クラスタリング方法',
      clusteringMethodTip:
        'RAPTORのクラスタリング方法を選択してください。AHCはより大きな最大クラスタ値を使用できますが、大規模な入力ではより多くのメモリを必要とする場合があります。',
      clusteringMethodGmm: 'GMM',
      clusteringMethodAhc: 'AHC',
      compilationTemplate: 'コンパイルテンプレート',
      compilationTemplateRequired: '演算子を選択してください',
      compilationTemplateUnavailable:
        '選択された演算子は利用できません（削除されたか、権限がありません）。別のものを選択してください',
      createTemplate: 'テンプレートを作成',
      scopeFile: 'ファイル',
      vietnamese: 'ベトナム語',
      tagName: 'タグ',
      tagMessage: 'タグを選択してください',
      frequency: '頻度',
      frequencyMinMessage: '頻度は {{min}} 以上でなければなりません',
      frequencyMaxMessage: '頻度は {{max}} 以下でなければなりません',
      searchTags: 'タグを検索',
      tagCloud: 'クラウド',
      tagTable: 'テーブル',
      tagSet: 'タグセット',
      tagSetTip:
        '\n     <p> 1つまたは複数のタグデータセットを選択すると、データセット内のチャンクに自動的にタグが付与されます。詳細は https://ragflow.io/docs/dataset_configuration#basic-information をご覧ください。</p>\n<p>ユーザーのクエリにも自動的にタグが付与されます。</p>\nこの自動タグ付け機能は、既存のデータセットにドメイン固有の知識をもう一層追加することで、検索精度を向上させます。\n<p>自動タグ付けと自動キーワードの違い:</p>\n<ul>\n  <li>タグデータセットはユーザーが定義したクローズドセットであるのに対し、LLMが抽出するキーワードはオープンセットとみなせます。</li>\n  <li>自動タグ付け機能を実行する前に、指定された形式でタグセットをアップロードする必要があります。</li>\n  <li>自動キーワード機能はLLMに依存しており、多くのトークンを消費します。</li>\n</ul>\n      ',
      topnTags: '上位N件のタグ',
      tags: 'タグ',
      addTag: 'タグを追加',
      useGraphRag: 'ナレッジグラフ',
      useGraphRagTip:
        '現在のデータセットのファイルチャンクに対してナレッジグラフを構築し、入れ子になったロジックを含むマルチホップの質問応答を強化します。詳細は https://ragflow.io/docs/knowledge_compilation/built_in_templates_and_dedicated_configuration#graph をご覧ください。',
      graphRagMethod: '方法',
      graphRagMethodTip:
        '\n      Light: （デフォルト）github.com/HKUDS/LightRAG が提供するプロンプトを使用して、エンティティと関係性を抽出します。このオプションは、トークン・メモリ・計算リソースの消費が少なくて済みます。</br>\n      General: github.com/microsoft/graphrag が提供するプロンプトを使用して、エンティティと関係性を抽出します。</br>\n      NER: spaCyのNERとルールベースのキーワード抽出を使用して、エンティティと関係性を抽出します。抽出自体にLLMを必要としないため、高速でリソース効率に優れています。',
      graphRagBatchChunkTokenSize: 'バッチチャンクのトークンサイズ',
      graphRagBatchChunkTokenSizeTip:
        'ナレッジグラフのエンティティ・関係抽出のためにLLMへ送信する、チャンクの各バッチのトークン上限です。NERには適用されません。',
      resolution: 'エンティティ解決',
      resolutionTip:
        'エンティティの重複排除を切り替えるスイッチです。有効にすると、LLMが「2025」と「the year of 2025」、または「IT」と「Information Technology」のような類似エンティティを統合し、より正確なグラフを構築します。',
      community: 'コミュニティレポート',
      communityTip:
        'ナレッジグラフにおいて、コミュニティとは関係性によって結び付けられたエンティティのクラスタです。LLMに各コミュニティの要約（コミュニティレポートと呼ばれます）を生成させることができます。詳細はこちらをご覧ください: https://www.microsoft.com/en-us/research/blog/graphrag-improving-global-search-via-dynamic-community-selection/',
      theDocumentBeingParsedCannotBeDeleted:
        'パース中のドキュメントは削除できません',
      lastWeek: '先週比',
      top: '上位',
    },

    chunk: {
      chunk: 'チャンク',
      chunks: 'チャンク',
      createChunk: 'チャンクを作成',
      editChunk: 'チャンクを編集',
      bulk: '一括',
      selectAll: 'すべて選択',
      enabledSelected: '選択を有効化',
      disabledSelected: '選択を無効化',
      deleteSelected: '選択を削除',
      all: 'すべて',
      enabled: '有効',
      disabled: '無効',
      keyword: 'キーワード',
      function: '機能',
      chunkMessage: '値を入力してください！',
      full: '全文',
      ellipse: '省略',
      graph: 'ナレッジグラフ',
      mind: 'マインドマップ',
      question: '質問',
      questionTip: `質問が指定されている場合、チャンクの埋め込みはそれらに基づきます。`,
      noChange: '変更が行われなかったため、何も送信されませんでした。',
      processingTip:
        '送信されました。チャンクはバックグラウンドで処理されています。',
      updated: 'チャンクの内容が更新されました。最新の内容を確認してください。',
      processingLater:
        'バックグラウンドで処理中です。しばらくしてから再度確認してください。',
      type: 'タイプ',

      docType: {
        image: '画像',
        table: 'テーブル',
        text: 'テキスト',
      },

      size: 'サイズ',
      uploadedTime: 'アップロード日時',
      image: '画像',
      imageUploaderTitle:
        '新しい画像をアップロードして、この画像チャンクを更新してください。',
      chunkResult: 'チャンク結果',
      chunkResultTip:
        '埋め込みおよび検索に使用されるチャンク分割済みセグメントを表示します。',
      representation: '表現形式',

      representationKinds: {
        knowledge_graph: 'ナレッジグラフ',
        mind_map: 'マインドマップ',
        page_index: 'ページインデックス',
        tree: 'ツリー',
        raptor: 'RAPTOR',
      },

      enable: '有効化',
      disable: '無効化',
      delete: '削除',
    },

    chat: {
      chatSupport: 'チャットサポート',
      replyInstantly: '通常、即座に返信します',
      typeYourMessage: 'メッセージを入力...',
      messagePlaceholder: 'メッセージを入力してください...',
      addPhotosAndFiles: '写真とファイルを追加',
      exit: '終了',
      multipleModels: '複数モデル',
      applyModelConfigs: 'モデル設定を適用',
      conversations: '会話一覧',
      chatApps: 'チャットアプリ',
      newConversation: '新しい会話',
      createAssistant: 'アシスタントを作成',
      assistantSetting: 'アシスタント設定',
      promptEngine: 'プロンプトエンジン',
      modelSetting: 'モデル設定',
      chat: 'チャット',
      newChat: '新しいチャット',
      send: '送信',
      sendPlaceholder: 'アシスタントにメッセージを送信...',
      chatConfiguration: 'チャット設定',

      chatConfigurationDescription:
        '選択したデータセット（知識ベース）にチャットアシスタントを設定してください！ 💕',

      assistantName: 'アシスタント名',
      assistantNameMessage: 'アシスタント名は必須です',
      namePlaceholder: '例: 履歴書アシスタント',
      assistantAvatar: 'アシスタントのアバター',
      language: '言語',
      emptyResponse: '空の応答',
      emptyResponseTip: `ナレッジベースに該当する内容がない場合、この応答が使用されます。`,
      emptyResponseMessage: `ナレッジベースから関連する情報が取得できなかった場合に発動します。ナレッジベースが選択されていない場合、このフィールドをクリアしてください。`,
      setAnOpener: 'オープニングメッセージを設定',
      setAnOpenerInitial: `こんにちは！ 私はあなたのアシスタントです。何をお手伝いしましょうか？`,
      setAnOpenerTip: 'お客様をどのように歓迎しますか？',
      knowledgeBases: 'ナレッジベース',
      knowledgeBasesMessage: '選択してください',
      datasetUnavailable:
        '選択されたデータセットは利用できません（削除されたか、チャンクがありません）。再選択してください',

      knowledgeBasesTip:
        '関連付けるナレッジベースを選択してください。空のナレッジベースはドロップダウンリストに表示されません。',

      system: 'システムプロンプト',

      systemInitialValue: `あなたはインテリジェントなアシスタントです。質問に答えるためにナレッジベースの内容を要約してください。ナレッジベースのデータをリストし、詳細に答えてください。すべてのナレッジベースの内容が質問に関連しない場合、回答には「ナレッジベースにはお探しの回答が見つかりません！」という文を含める必要があります。回答はチャット履歴を考慮する必要があります。
      こちらがナレッジベースです：
      {knowledge}
      上記がナレッジベースです。`,

      systemMessage: '入力してください！',
      knowledgePlaceholderMessage:
        'データセットが選択されていますが、システムプロンプトに {knowledge} プレースホルダがないため、取得したコンテンツを挿入できません。システムプロンプトに {knowledge} を追加するか、データセットを削除してください。',

      systemTip:
        'LLMが質問に答える際に従う指示を設定します。モデルがネイティブで推論をサポートしている場合、推論を停止するためにプロンプトに //no_thinking を追加できます。',

      topN: 'トップN',
      topNTip: `類似度スコアがしきい値を超えるチャンクのうち、上位N件のみがLLMに供給されます。`,
      rerankCandidatesCount: 'リランキング候補数',
      rerankCandidatesCountTip: 'リランキング用に取得する候補チャンクの数。',
      rerankCandidatesCountValidation:
        'リランキング候補数は Top N 以上でなければなりません。',
      variable: '変数',
      variableTip: `RAGFlowのチャットアシスタント管理APIと組み合わせて使用することで、変数はより柔軟なシステムプロンプト戦略を開発するのに役立ちます。定義された変数は、LLMのプロンプトの一部として「システムプロンプト」で使用されます。{knowledge}は、指定された知識ベースから取得された部分を表す特別な予約変数であり、「システムプロンプト」ではすべての変数を波括弧{}で囲む必要があります。詳細はhttps://ragflow.io/docs/chat_configuration#system-promptを参照してください。`,
      add: '追加',
      key: 'キー',
      variableKeyMessage: '変数キーを入力してください',
      optional: 'オプション',
      operation: '操作',
      model: 'モデル',
      modelTip: '大規模言語チャットモデル',
      tokensSpent: '{{total}} トークン（入力 {{prompt}}、出力 {{completion}}）',
      turnElapsed: '{{seconds}}秒',
      decisionModel: '判定モデル',
      decisionModelTip:
        '取得したチャンクをLLMに渡す前に、ユーザーのクエリに関連しているかを評価します。この機能を有効にするには、設定 → モデルプロバイダーで判定モデルを設定し、ここで選択してください。デフォルトでは判定モデルは使用されません。',
      modelMessage: '選択してください！',
      modelEnabledTools: '有効化されたツール',

      modelEnabledToolsTip:
        'モデルで使用するツールを1つ以上選択してください。ツール呼び出しをサポートしていないモデルでは効果がありません。',

      freedom: '自由度',
      improvise: '自由に',
      precise: '正確に',
      balance: 'バランス',
      custom: 'カスタム',
      freedomTip: `'正確に'は、LLMが慎重に質問に答えることを意味します。'自由に'は、LLMが多く話し、自由に答えることを望むことを意味します。'バランス'は、慎重さと自由さの間のバランスを取ることを意味します。`,
      temperature: '温度',
      temperatureMessage: '温度は必須です',

      temperatureTip:
        'このパラメータは、モデルによる予測のランダム性を制御します。温度が低いほど、モデルは回答に自信を持ち、温度が高いほど、より創造的で多様な回答を生成します。',

      topP: 'Top P',
      topPMessage: 'Top Pは必須です',

      topPTip:
        '"核サンプリング"とも呼ばれ、このパラメータは、サンプリングする単語の小さなセットを選択するためのしきい値を設定します。最も可能性の高い単語に焦点を当て、可能性の低い単語を切り捨てます。',

      presencePenalty: '存在ペナルティ',
      presencePenaltyMessage: '存在ペナルティは必須です',

      presencePenaltyTip:
        'これは、会話中に既に登場した単語にペナルティを課すことで、モデルが同じ情報を繰り返すのを防ぎます。',

      frequencyPenalty: '頻度ペナルティ',
      frequencyPenaltyMessage: '頻度ペナルティは必須です',

      frequencyPenaltyTip:
        '存在ペナルティと同様に、モデルが同じ単語を頻繁に繰り返す傾向を減少させます。',

      maxTokens: '最大トークン数',
      maxTokensMessage: '最大トークン数は必須です',
      maxTokensTip: `モデルの最大コンテキストサイズ。無効または不正な値はエラーになります。デフォルトは512。`,
      maxTokensInvalidMessage: '最大トークン数に有効な数値を入力してください。',
      maxTokensMinMessage: '最大トークン数は0以上でなければなりません。',
      quote: '引用を表示',
      quoteTip: '元のテキストの出典を表示しますか？',
      selfRag: 'Self-RAG',

      selfRagTip:
        '詳細は次を参照してください：https://huggingface.co/papers/2310.11511',

      overview: 'チャットID',
      pv: 'メッセージ数',
      uv: 'アクティブユーザー数',
      speed: 'トークン出力速度',
      tokens: '消費トークン数',
      round: 'セッションインタラクション数',
      thumbUp: '顧客満足度',
      preview: 'プレビュー',
      embedded: '埋め込み',
      serviceApiEndpoint: 'サービスAPIエンドポイント',
      apiKey: 'APIキー',
      apiReference: 'APIドキュメント',
      dateRange: '日付範囲：',
      backendServiceApi: 'APIサーバー',
      createNewKey: '新しいキーを作成',
      created: '作成日',
      action: 'アクション',
      embedModalTitle: 'ウェブサイトに埋め込む',
      embedUserIdPlaceholder: '例: user-001',
      embedUserIdTooltip:
        '埋め込みページのエンドユーザーを識別する文字列（最大255文字）です。埋め込みURLに userId パラメータとして付加されます。',
      comingSoon: '近日公開',
      fullScreenTitle: '全画面埋め込み',

      fullScreenDescription:
        '以下のiframeをウェブサイトの希望する場所に埋め込んでください',

      partialTitle: '部分埋め込み',
      extensionTitle: 'Chrome拡張機能',
      tokenError: 'まずAPIトークンを作成してください！',
      betaError: 'システム設定ページからRAGFlow APIキーを取得してください。',
      searching: '検索中...',
      parsing: '解析中',
      uploading: 'アップロード中',
      uploadFailed: 'アップロード失敗',
      regenerate: '再生成',
      read: 'コンテンツを読む',
      tts: 'テキスト読み上げ',

      ttsTip:
        '音声変換を使用して音声を再生するには、まず設定でTTS（音声変換モデル）を選択してください。',

      relatedQuestion: '関連質問',
      answerTitle: '回答',
      multiTurn: 'マルチターン最適化',

      multiTurnTip:
        'マルチラウンドの会話では、ナレッジベースへのクエリが最適化されます。大規模モデルが呼び出され、追加のトークンが消費されます。',

      howUseId: 'チャットIDの使い方？',
      description: 'アシスタントの説明',
      descriptionPlaceholder: '例: 履歴書用のチャットアシスタント',
      keyword: 'キーワード解析',
      keywordTip: `LLMでユーザーの質問を解析し、重要キーワードを抽出して関連性計算で強調します。長文クエリに有効ですが応答速度が遅くなります。`,

      languageTip:
        '選択した言語で文をリライトできます。未選択の場合は直近の質問の言語が使われます。',

      avatarHidden: 'アバターを非表示',
      locale: 'ロケール',
      selectLanguage: '言語を選択',
      reasoning: '推論',
      reasoningTip: `Deepseek-R1 や OpenAI o1 のように、推論ワークフローを有効にできます。ステップごとの論理展開で複雑な質問への正確さが向上します。`,
      webSearch: 'Web検索',
      webSearchProvider: 'Web検索プロバイダー',
      webSearchProviderTip:
        'インターネット検索が有効なときに使うサービスを選択します。',
      webSearchProviderPlaceholder: 'Web検索プロバイダーを選択',
      webSearchApiKeyRequired:
        '選択したプロバイダーにはAPIキーが必要です。キーがないとインターネット検索は行われず、スイッチも表示されません。',
      webSearchApiKeyLabel: '{{provider}} APIキー',
      anysearchApiKeyTip:
        '任意。AnySearchはキーなしで動作します。キーを追加すると自分のアカウントのクォータを使えます。サービスの制限が適用されます。',
      anysearchApiKeyMessage: '任意 - 匿名検索の場合は空欄にしてください',
      braveApiKeyTip:
        'Brave Searchが選択されている場合、そのWeb結果がデータセット検索を補完します。すべてのBraveエンドポイントにはキーが必要です。',
      braveApiKeyMessage: 'Brave Search APIキーを入力してください',
      exaApiKeyTip:
        '必須。Exaが選択されている場合、そのWeb結果がデータセット検索を補完します。月1,000リクエストの無料枠でもキーが必要です。',
      exaApiKeyMessage: 'Exa APIキーを入力してください',
      firecrawlApiKeyTip:
        'Firecrawlが選択されている場合、その検索結果がデータセット検索を補完します。取得されるのは検索スニペットのみで、ページ全体のスクレイピングは行われません。',
      firecrawlApiKeyMessage: 'Firecrawl APIキーを入力してください',
      keirolabsApiKeyTip:
        'Keirolabsが選択されている場合、そのWeb結果がデータセット検索を補完します。',
      keirolabsApiKeyMessage: 'Keirolabs APIキーを入力してください',
      linkupApiKeyTip:
        'Linkupが選択されている場合、そのWeb結果がデータセット検索を補完します。',
      linkupApiKeyMessage: 'Linkup APIキーを入力してください',
      parallelApiKeyTip:
        'Parallelが選択されている場合、その検索抜粋がデータセット検索を補完します。',
      parallelApiKeyMessage: 'Parallel APIキーを入力してください',
      perplexityApiKeyTip:
        'Perplexityが選択されている場合、Perplexity Search APIの結果がデータセット検索を補完します。',
      perplexityApiKeyMessage: 'Perplexity APIキーを入力してください',
      queritApiKeyTip:
        'Queritが選択されている場合、そのWeb検索結果がデータセット検索を補完します。',
      queritApiKeyMessage: 'Querit APIキーを入力してください',
      search1apiApiKeyTip:
        'Search1APIが選択されている場合、そのWeb検索結果がデータセット検索を補完します。',
      search1apiApiKeyMessage: 'Search1API APIキーを入力してください',
      searchapiApiKeyTip:
        'SearchApiが選択されている場合、そのGoogle Web検索結果がデータセット検索を補完します。',
      searchapiApiKeyMessage: 'SearchApi APIキーを入力してください',
      serplyApiKeyTip:
        'Serplyが選択されている場合、そのWeb検索結果がデータセット検索を補完します。',
      serplyApiKeyMessage: 'Serply APIキーを入力してください',
      specstreamApiKeyTip:
        'SpecStreamが選択されている場合、そのWeb検索結果がデータセット検索を補完します。',
      specstreamApiKeyMessage: 'SpecStream APIキーを入力してください',

      tavilyApiKeyTip:
        'ここにTavilyのAPIキーを設定すると、ナレッジベース検索に加えてウェブ検索も利用できます。',

      tavilyApiKeyMessage: 'Tavily APIキーを入力してください',
      youcomApiKeyTip:
        '任意。You.comはレート制限付きエンドポイントではキーなしで動作します。キーを追加すると制限が緩和されます。',
      youcomApiKeyMessage: '任意 — 無料枠を使う場合は空欄にしてください',
      webSearchApiKeyHelp: '取得方法はこちら',
      crossLanguage: 'クロス言語検索',
      crossLanguageTip: `1つ以上の言語を選択すると、その言語でも検索します。未選択の場合は元の言語で検索します。`,
      createChat: 'チャットを作成',
      metadata: 'メタデータ',

      metadataTip:
        'メタデータ（タグ、カテゴリ、アクセス権限など）を使って、関連情報の検索を制御・絞り込みます。',

      conditions: '条件',
      addCondition: '条件を追加',

      meta: {
        disabled: '無効',
        auto: '自動',
        manual: '手動',
        semi_auto: '半自動',
      },

      cancel: 'キャンセル',
      chatSetting: 'チャット設定',
      showChunkMetadata: 'チャンクのメタデータを表示',

      showChunkMetadataTip:
        '取得したテキストチャンクの横に文書メタデータ（タイトル、ページ番号、アップロード日など）を表示します',

      metadataFields: 'メタデータフィールド',

      metadataFieldsTip:
        '各チャンクに表示するメタデータフィールドを選択してください',

      emptyResponsePlaceholder:
        'お探しの回答はデータセット内に見つかりませんでした！',
      knowledgeBasesPlaceholder: '値を選択してください',
      systemPlaceholder:
        'あなたは有能なアシスタントです。主な役割は、提供されたナレッジベースの内容のみに基づいて質問に回答することです。\n\n**基本ルール:**\n  - 回答は**必ず**このデータセットのみから導き出してください: {knowledge}。\n  - **情報がある場合**: 内容を要約して詳細な回答を行ってください。\n  - **情報がない場合**: 回答には次の文をそのまま含めてください: "お探しの回答はナレッジベース内に見つかりませんでした！"\n  - **常に**会話履歴全体を考慮してください。',
      thinking: '思考',
      thinkingMode: '思考',
      thought: '思考',
      thinkingDefault: 'システムデフォルト',
      thinkingEnabled: '有効',
      thinkingDisabled: '無効',
      thinkingLevelNone: 'Naive',
      thinkingLevelAgentic: 'Agentic',
      naiveSettings: 'Naive',
      agenticSettings: 'Agentic',
      agenticTemplate: 'Agenticテンプレート',
      agenticTemplateTip:
        'エージェント型RAGエージェントが実行に使うシステムテンプレート。編集するとこのチャットの同梱デフォルトを上書きします。リセットすると元に戻ります。',
      agenticTemplateTooLong: 'テンプレートは32768文字以内でなければなりません',
      resetToDefault: 'デフォルトに戻す',
      thinkingTip:
        'Qwen、Kimi、GLMの公式モデルプロバイダーの思考モードのみを制御します。システムデフォルトでは、処理の長時間化を防ぐためQwenの思考を無効にします。',
      published: '公開済み',
      publishedTooltip:
        'この埋め込みに公開バージョンを使用します。有効にすると、生成されるURLに release=true が含まれます。',
      embedType: '埋め込みタイプ',
      fullscreenChat: '全画面チャット（従来のiframe）',
      floatingWidget: 'フローティングウィジェット（Intercomスタイル）',
      theme: 'テーマ',
      light: 'ライト',
      dark: 'ダーク',
      enableStreaming: 'ストリーミング応答を有効にする',
      muteWidget: 'ウィジェットの音声をミュート',
      crossLanguagePlaceholder: '値を選択してください',
      metadataKeys: 'フィルター可能な項目',
      batchDeleteSessions: '一括削除',
      deleteSelectedConfirm: '選択した{{count}}件のセッションを削除しますか？',
    },

    setting: {
      gpustack: {
        serverUrl: 'GPUStack サーバー URL',
        serverUrlTip: 'RAGFlow コンテナから到達できる必要があります。',
        loopbackWarning:
          'localhost は RAGFlow コンテナ自体を指します。代わりに IP アドレスまたは host.docker.internal を使用してください。',
        apiKey: 'API キー',
        apiKeyTip:
          'GPUStack の「Access Control > API Keys」で作成してください。',
        apiKeyKeep: '保存済みのキーを使う場合は空欄のままにしてください',
        connect: '接続',
        connecting: '接続中...',
        connected:
          '接続しました。実行中のモデルが {{count}} 件見つかりました。',
        connectedShort: '{{count}} 件実行中',
        errorAuth:
          'GPUStack がこの API キーを拒否しました。「Access Control > API Keys」でキーを確認してください。',
        errorUnreachable:
          'RAGFlow からこのサーバーに到達できません。URL と、ポートが RAGFlow コンテナに対して開いているかを確認してください。',
        errorOther: 'モデル一覧を取得できませんでした: {{message}}',
        emptyTitle: '実行中のモデルが見つかりません',
        emptyBody:
          'GPUStack は、実行中でルートが有効なモデルだけを公開します。「Enable model route」をオンにしてモデルをデプロイしてから、更新してください。',
        emptyLink: '連携ガイドを読む',
        addModels: '{{count}} 件のモデルを追加',
        addSelected: '選択した {{count}} 件を追加',
        adding: '追加中...',
        refresh: '更新',
        editInstance: 'インスタンスを編集',
        saveInstance: 'インスタンスを保存',
        cancel: 'キャンセル',
        availableTitle: 'GPUStack で利用可能なモデル',
        addedTitle: '追加済みモデル',
        modelsLoadFailed:
          'このインスタンスのモデルを読み込めませんでした。ページを再読み込みして、もう一度お試しください。',
        notRunning: '停止中',
        notRunningTip:
          'GPUStack は現在このモデルを提供していないため、呼び出しは失敗します。',
        tokens: '{{count}} トークン',
        changeType: '{{name}} のモデルタイプ',
        select: '{{name}} を選択',
        remove: '{{name}} を削除',
        noAdded: 'まだモデルが追加されていません。',
        kind_chat: 'チャット',
        kind_vision: 'チャット + 画像',
        kind_embedding: '埋め込み',
        kind_rerank: 'リランク',
        kind_asr: '音声認識',
        kind_tts: '音声合成',
        typeHint:
          'タイプは GPUStack 由来です。GPUStack はモデルが画像を受け付けるかどうかを判別できないため、画像対応モデルでは「チャット + 画像」を選択してください。',
      },
      profile: 'プロファイル',
      displayLanguage: '表示言語',
      avatar: 'アバター‌',
      profileDescription: 'ここで写真と個人情報を更新してください。',
      editName: '名前を編集',
      editTimeZone: 'タイムゾーンを編集',
      editPassword: 'パスワードを編集',
      maxTokens: '最大トークン数',
      maxTokensMessage: '最大トークン数は必須です',
      maxTokensTip: `モデルの最大コンテキストサイズ。無効または不正な値はエラーになります。デフォルトは512。`,
      maxTokensInvalidMessage: '有効な数値を入力してください。',
      maxTokensMinMessage: '最大トークン数は0以上でなければなりません。',
      password: 'パスワード',

      passwordDescription:
        'パスワードを変更するには、現在のパスワードを入力してください。',

      model: 'モデルプロバイダー',
      modelDescription: 'ここでモデルパラメータとAPIキーを設定します。',
      team: 'チーム',
      system: 'システム',
      logout: 'ログアウト',
      api: 'API',
      username: 'ユーザー名',
      usernameMessage: 'ユーザー名を入力してください！',
      photo: 'あなたの写真',
      photoDescription: 'これはプロフィールに表示されます。',
      colorSchema: 'カラースキーマ',
      colorSchemaMessage: 'カラースキーマを選択してください！',
      colorSchemaPlaceholder: 'カラースキーマを選択',
      bright: '明るい',
      dark: '暗い',
      timezone: 'タイムゾーン',
      timezoneMessage: 'タイムゾーンを入力してください！',
      timezonePlaceholder: 'タイムゾーンを選択',
      email: 'メールアドレス',
      emailDescription: '登録後、メールアドレスは変更できません。',
      currentPassword: '現在のパスワード',
      currentPasswordMessage: 'パスワードを入力してください！',
      newPassword: '新しいパスワード',
      newPasswordMessage: 'パスワードを入力してください！',

      newPasswordDescription:
        '新しいパスワードは8文字以上でなければなりません。',

      confirmPassword: '新しいパスワードの確認',
      confirmPasswordMessage: 'パスワードを確認してください！',

      confirmPasswordNonMatchMessage:
        '入力した新しいパスワードが一致しません！',

      cancel: 'キャンセル',
      addedModels: '追加されたモデル',
      modelsToBeAdded: '追加されるモデル',
      addTheModel: 'モデルを追加',
      apiKey: 'APIキー',

      apiKeyMessage:
        'APIキーを入力してください（ローカルにデプロイされたモデルの場合は無視してください）。',
      credentialClearToRemove:
        '保存済みの認証情報を削除するには、このフィールドを空にしてください',
      apiKeyPlaceholder: 'APIキーを入力してください',

      apiKeyTip:
        'APIキーは、対応するLLMサプライヤーに登録することで取得できます。',
      aimlapiGetKey: 'APIキーを取得',

      showMoreModels: 'さらにモデルを表示',
      hideModels: 'モデルを隠す',
      baseUrl: 'ベースURL',

      baseUrlTip:
        'APIキーがOpenAIからのものであれば無視してください。他の中間プロバイダーはAPIキーと共にこのベースURLを提供します。',

      tongyiBaseUrlTip:
        '中国ユーザーの場合、記入不要または https://dashscope.aliyuncs.com/compatible-mode/v1 を使用してください。国際ユーザーは https://dashscope-intl.aliyuncs.com/compatible-mode/v1 を使用してください',

      siliconBaseUrlTip:
        '中国ユーザーの場合、入力不要または https://api.siliconflow.cn/v1 を使用してください。国際ユーザーは https://api.siliconflow.com/v1 を使用してください',

      tongyiBaseUrlPlaceholder: '（国際ユーザーのみ、ヒントをご覧ください）',

      minimaxBaseUrlTip:
        '国際ユーザーのみ：https://api.minimax.io/v1 を使用してください。',

      minimaxBaseUrlPlaceholder:
        '（国際ユーザーのみ、https://api.minimax.io/v1 を入力してください）',

      modify: '変更',
      systemModelSettings: 'デフォルトモデルを設定する',
      chatModel: 'チャットモデル',

      chatModelTip:
        '新しく作成されたナレッジベースが使用するデフォルトのチャットLLM。',
      decisionModel: '判定モデル',
      decisionModelTip:
        '検索で取得した文章をLLMに提示する価値があるかを判断するモデルです。未設定の場合、取得したテキストはフィルタリングされません。',

      embeddingModel: '埋め込みモデル',

      embeddingModelTip:
        '新しく作成された各ナレッジベースのデフォルト埋め込みモデルです。ドロップダウンから埋め込みモデルが見つからない場合は、RAGFlowスリムエディション（埋め込みモデルを含まない）を使用しているか、「モデルプロバイダー」ページを確認して、モデルプロバイダーがこのモデルをサポートしているかどうかを確認してください。',
      scoringModel: 'スコアリング',
      scoringModelTip:
        'Scored Switch のデフォルトモデル。スコアリングタイプで追加されたモデルだけがここに表示されます。',

      img2txtModel: '画像からテキストへのモデル',

      img2txtModelTip:
        '新しく作成された知識ベースごとのデフォルトのimg2txtモデル。それは画像や動画を説明します。ドロップダウンからモデルが見つからない場合は、「モデルプロバイダー」ページを確認して、モデルプロバイダーがこのモデルをサポートしているかどうかを確認してください。',

      sequence2txtModel: 'シーケンスからテキストへのモデル',

      sequence2txtModelTip:
        '新しく作成されたナレッジベースが使用するデフォルトのASRモデル。音声を対応するテキストに変換するために使用します。ドロップダウンからモデルが見つからない場合は、「モデルプロバイダー」ページを確認して、モデルプロバイダーがこのモデルをサポートしているかどうかを確認してください。',

      rerankModel: '再ランクモデル',
      rerankModelTip: `チャンクをrerankingするためのデフォルトのrerankモデル。ドロップダウンからモデルが見つからない場合は、「モデルプロバイダー」ページを確認して、ご使用のモデルプロバイダーがこのモデルをサポートしているかをご確認ください。`,
      ttsModel: 'TTSモデル',

      ttsModelTip:
        'デフォルトのtext-to-speechモデル。ドロップダウンからモデルが見つからない場合は、「モデルプロバイダー」ページを確認して、ご使用のモデルプロバイダーがこのモデルをサポートしているかをご確認ください。',

      workspace: 'ワークスペース',
      upgrade: 'アップグレード',
      addLlmTitle: 'LLMを追加',
      editLlmTitle: '{{name}}モデルを編集',
      editModel: 'モデルを編集',
      modelName: 'モデル名',
      modelID: 'モデルID',
      modelUid: 'モデルUID',
      modelNameMessage: 'モデル名を入力してください！',
      modelType: 'モデルタイプ',
      modelTypeMessage: 'モデルタイプを入力してください！',
      addLlmBaseUrl: 'ベースURL',
      baseUrlNameMessage: 'ベースURLを入力してください',
      mwsApiUrl: 'API URL',
      mwsApiUrlMessage: 'MWSプロジェクトのAPI URLを入力してください',
      mwsApiUrlPlaceholder: 'https://gpt.mwsapis.ru/projects/<project>',
      mwsToken: 'トークン',
      mwsTokenMessage: 'MWSトークンを入力してください',
      mwsTokenPlaceholder: 'MWSサービスアカウントのAPIキー',

      paddleocr: {
        apiUrl: 'PaddleOCR API URL',
        apiUrlPlaceholder: '例：https://paddleocr-server.com/layout-parsing',
        accessToken: 'AI Studio アクセストークン',
        accessTokenPlaceholder: 'AI Studio のトークン',
        algorithm: 'PaddleOCR アルゴリズム',
        selectAlgorithm: 'アルゴリズムを選択',
        modelNamePlaceholder: '例：paddleocr-from-env-1',
        modelNameRequired: 'モデル名は必須です',
        apiUrlRequired: 'PaddleOCR API URL は必須です',
      },

      vision: 'ビジョンをサポートしていますか？',
      ollamaLink: '{{name}}を統合する方法',
      FishAudioLink: 'FishAudioの使用方法',
      TencentCloudLink: 'TencentCloud ASRの使用方法',
      volcModelNameMessage: 'モデル名を入力してください！',
      addEndpointID: 'Model ID',
      endpointIDMessage: 'モデルのModel IDを入力してください',
      addArkApiKey: 'VOLC ARK_API_KEY',
      ArkApiKeyMessage: 'ARK_API_KEYを入力してください',
      bedrockModelNameMessage: 'モデル名を入力してください',
      addBedrockEngineAK: 'アクセスキー',
      bedrockAKMessage: 'アクセスキーを入力してください',
      addBedrockSK: 'シークレットキー',
      bedrockSKMessage: 'シークレットキーを入力してください',
      bedrockRegion: 'AWSリージョン',
      bedrockRegionMessage: '選択してください',
      'us-east-1': '米国東部（バージニア北部）',
      'us-west-2': '米国西部（オレゴン）',
      'ap-southeast-1': 'アジア太平洋（シンガポール）',
      'ap-northeast-1': 'アジア太平洋（東京）',
      'eu-central-1': 'ヨーロッパ（フランクフルト）',
      'us-gov-west-1': 'AWS GovCloud（米国西部）',
      'ap-southeast-2': 'アジア太平洋（シドニー）',
      addTencentCloudSID: 'TencentCloudシークレットID',
      TencentCloudSIDMessage: 'シークレットIDを入力してください',
      addTencentCloudSK: 'TencentCloudシークレットキー',
      TencentCloudSKMessage: 'シークレットキーを入力してください',
      SparkModelNameMessage: 'Sparkモデルを選択してください',
      addSparkAPIPassword: 'Spark APIパスワード',
      SparkAPIPasswordMessage: 'APIパスワードを入力してください',
      addSparkAPPID: 'Spark APPID',
      SparkAPPIDMessage: 'APPIDを入力してください',
      addSparkAPISecret: 'Spark APIシークレット',
      SparkAPISecretMessage: 'APIシークレットを入力してください',
      addSparkAPIKey: 'Spark APIキー',
      SparkAPIKeyMessage: 'APIキーを入力してください',
      yiyanModelNameMessage: 'モデル名を入力してください',
      addyiyanAK: 'yiyan APIキー',
      yiyanAKMessage: 'APIキーを入力してください',
      addyiyanSK: 'yiyanシークレットキー',
      yiyanSKMessage: 'シークレットキーを入力してください',
      FishAudioModelNameMessage: '音声合成モデルに名前を付けてください',
      addFishAudioAK: 'Fish Audio APIキー',
      FishAudioAKMessage: 'APIキーを入力してください',
      addFishAudioAKMessage: 'APIキーを入力してください',
      addFishAudioRefID: 'FishAudio参照ID',
      FishAudioRefIDMessage:
        'リファレンスIDを入力してください（空欄の場合はデフォルトモデルを使用します）。',

      addFishAudioRefIDMessage:
        '参照IDを入力してください（デフォルトモデルを使用する場合は空白のままにしてください）。',

      GoogleModelIDMessage: 'モデルIDを入力してください！',
      addGoogleProjectID: 'プロジェクトID',
      GoogleProjectIDMessage: 'プロジェクトIDを入力してください',

      addGoogleServiceAccountKey: 'サービスアカウントキー',

      GoogleServiceAccountKeyMessage:
        'サービスアカウントの JSON キーを、そのまま、または base64 エンコードして貼り付けてください',

      addGoogleRegion: 'Google Cloudリージョン',
      GoogleRegionMessage: 'Google Cloudリージョンを入力してください',
      GoogleRegionTip:
        'Vertex AI のロケーション。global（デフォルト）ではほとんどの Gemini モデルを利用できますが、データ所在地は保証されません。マルチリージョン（eu、us）またはリージョンを選択する場合は、Google がモデルごとに示しているデータ所在地に関する確約を確認してください。処理が選択したリージョンや国の中で行われるとは限りません。利用できるモデルはロケーションによって異なります。',
      modelProvidersWarn: `まず<b>設定 > モデルプロバイダー</b>で埋め込みモデルとLLMの両方を追加してください。その後、「デフォルトモデルを設定する」で設定します。`,
      apiVersion: 'APIバージョン',
      apiVersionMessage: 'APIバージョンを入力してください',
      scalewayBaseUrlPlaceholder: 'https://api.scaleway.ai/<project_id>/v1',
      scalewayBaseUrlTip:
        '<project_id> を自分のScalewayプロジェクトIDに置き換えるか、専用デプロイメントのURLを入力してください。',
      add: '追加',
      updateDate: '更新日',
      role: '役割',
      invite: '招待',
      agree: '承認',
      refuse: '拒否',
      teamMembers: 'チームメンバー',
      joinedTeams: '参加したチーム',
      sureDelete: 'このメンバーを削除してもよろしいですか？',
      quit: '退出',
      sureQuit: '参加したチームから退出してもよろしいですか？',

      modelsToBeAddedTooltip:
        'モデルプロバイダーがリストにないが「OpenAI互換」を謳っている場合は、OpenAI-API-compatible カードを選択して関連モデルを追加してください。',

      Verify: '検証',
      keyValid: 'APIキーは有効です。',
      keyInvalid: 'APIキーは無効です。',
      enableToolCall: 'ツール呼び出しを有効化',
      enableToolCallTip:
        '選択したモデルタイプがツール呼び出しに対応している場合、このモデルによるツール呼び出しを許可します。',
      deleteModel: 'モデルを削除',
      bedrockCredentialsHint:
        'ヒント: AWS IAM認証を使用する場合は、ACCESS KEY / SECRET KEYを空欄のままにしてください。',
      awsAuthModeAccessKeySecret: 'アクセスキー',
      awsAuthModeIamRole: 'IAMロール',
      awsAuthModeAssumeRole: 'ロールの引き受け',
      awsAccessKeyId: 'AWSアクセスキーID',
      awsSecretAccessKey: 'AWSシークレットアクセスキー',
      awsRoleArn: 'AWSロールARN',
      awsRoleArnMessage: 'AWSロールARNを入力してください',
      awsAssumeRoleTip:
        'このモードを選択すると、Amazon EC2インスタンスが既存のロールを引き受けてAWSサービスにアクセスします。追加の認証情報は必要ありません。',
      modelEmptyTip:
        '利用可能なモデルがありません。<br>右側のパネルからモデルを追加してください。',
      sourceEmptyTip:
        'データソースがまだ追加されていません。以下から選択して接続してください。',
      seconds: '秒',
      minutes: '分',
      edit: '編集',
      cropTip:
        '選択エリアをドラッグして画像の切り抜き位置を選び、スクロールで拡大縮小できます',
      cropImage: '画像を切り抜き',
      selectModelPlaceholder: 'モデルを選択',
      configureModelTitle: 'モデルを設定',
      connectorNameTip: 'コネクタを識別するための分かりやすい名前です',
      syncDeletedFiles: '削除されたファイルを同期',
      dataSourceFieldName: '名前',
      dataSourceFieldSource: 'ソース',
      dataSourceFieldTenantId: 'テナントID',
      dataSourceFieldClientId: 'クライアントID',
      dataSourceFieldClientSecret: 'クライアントシークレット',
      dataSourceFieldFolderPathOptional: 'フォルダパス',
      dataSourceFieldBatchSize: 'バッチサイズ',
      dataSourceFieldMailFolder: 'メールフォルダ',
      dataSourceFieldMailboxUserIds: 'メールボックスユーザーID',
      dataSourceFieldInstanceUrl: 'インスタンスURL',
      dataSourceFieldObjects: 'オブジェクト',
      dataSourceFieldApiVersion: 'APIバージョン',
      dataSourceFieldAuthMode: '認証モード',
      dataSourceFieldAccountName: 'アカウント名',
      dataSourceFieldAccountKey: 'アカウントキー',
      dataSourceFieldConnectionString: '接続文字列',
      dataSourceFieldContainerUrl: 'コンテナURL',
      dataSourceFieldSasToken: 'SASトークン',
      dataSourceFieldContainerName: 'コンテナ名',
      dataSourceFieldPrefixOptional: 'プレフィックス',
      dataSourceFieldFeedUrl: 'フィードURL',
      dataSourceFieldSitemapUrl: 'サイトマップURL',
      dataSourceFieldUrlFilter: 'URLフィルター（正規表現）',
      dataSourceFieldFollowPdfLinks: 'PDFリンクをたどる',
      dataSourceFieldRestrictPdfToDomain:
        'PDFをサイトマップのドメイン内に制限する',
      dataSourceFieldUserAgent: 'User-Agent',
      dataSourceFieldGcsAccessKeyId: 'GCSアクセスキーID',
      dataSourceFieldGcsSecretAccessKey: 'GCSシークレットアクセスキー',
      dataSourceFieldBucketName: 'バケット名',
      dataSourceFieldOciNamespace: 'OCIネームスペース',
      dataSourceFieldOciRegion: 'OCIリージョン',
      dataSourceFieldOciAccessKeyId: 'OCIアクセスキーID',
      dataSourceFieldOciSecretAccessKey: 'OCIシークレットアクセスキー',
      dataSourceFieldR2AccountId: 'R2アカウントID',
      dataSourceFieldR2AccessKeyId: 'R2アクセスキーID',
      dataSourceFieldR2SecretAccessKey: 'R2シークレットアクセスキー',
      dataSourceFieldNotionIntegrationToken: 'Notionインテグレーショントークン',
      dataSourceFieldRootPageId: 'ルートページID',
      dataSourceFieldDiscordBotToken: 'Discord Botトークン',
      dataSourceFieldServerIds: 'サーバーID',
      dataSourceFieldChannels: 'チャンネル',
      dataSourceFieldXquikApiKey: 'Xquik APIキー',
      dataSourceFieldXquikQuery: 'X検索クエリ',
      dataSourceFieldXquikQueryType: '結果の並び順',
      dataSourceFieldXquikPageSize: '1ページあたりの投稿数',
      dataSourceFieldPrimaryAdminEmail: 'プライマリ管理者メールアドレス',
      dataSourceFieldOauthTokenJson: 'OAuthトークンJSON',
      dataSourceFieldMyDriveEmails: 'マイドライブのメールアドレス',
      dataSourceFieldSharedFolderUrls: '共有フォルダURL',
      dataSourceFieldMoodleUrl: 'Moodle URL',
      dataSourceFieldApiToken: 'APIトークン',
      dataSourceFieldSlackBotToken: 'Slack Botトークン',
      dataSourceFieldSiteUrl: 'サイトURL',
      dataSourceFieldWebdavServerUrl: 'WebDAVサーバーURL',
      dataSourceFieldUsername: 'ユーザー名',
      dataSourceFieldPassword: 'パスワード',
      dataSourceFieldRemotePath: 'リモートパス',
      dataSourceFieldAccessToken: 'アクセストークン',
      dataSourceFieldBoxOauthConfiguration: 'Box OAuth設定',
      dataSourceFieldFolderId: 'フォルダID',
      dataSourceFieldBaseId: 'ベースID',
      dataSourceFieldTableNameOrId: 'テーブル名またはID',
      dataSourceFieldOperatorId: 'オペレーターID',
      dataSourceFieldProjectOwner: 'プロジェクトオーナー',
      dataSourceFieldProjectName: 'プロジェクト名',
      dataSourceFieldGitlabPersonalAccessToken:
        'GitLabパーソナルアクセストークン',
      dataSourceFieldGitlabUrl: 'GitLab URL',
      dataSourceFieldIncludeIssues: 'Issueを含める',
      dataSourceFieldWorkspaceId: 'ワークスペースID',
      dataSourceFieldProjectIds: 'プロジェクトID',
      dataSourceFieldTeamId: 'チームID',
      dataSourceFieldRepositoryOwner: 'リポジトリオーナー',
      dataSourceFieldRepositoryName: 'リポジトリ名',
      dataSourceFieldGithubAccessToken: 'GitHubアクセストークン',
      dataSourceFieldHost: 'ホスト',
      dataSourceFieldPort: 'ポート',
      dataSourceFieldMailboxes: 'メールボックス',
      dataSourceFieldPollRange: 'ポーリング範囲',
      dataSourceFieldZendeskDomain: 'Zendeskドメイン',
      dataSourceFieldZendeskEmail: 'Zendeskメールアドレス',
      dataSourceFieldZendeskToken: 'Zendeskトークン',
      dataSourceFieldMaydayClientId: 'クライアントID',
      dataSourceFieldMaydayClientSecret: 'クライアントシークレット',
      dataSourceFieldMaydayBaseUrl: 'APIベースURL',
      dataSourceFieldMaydayTokenUrl: 'OAuthトークンURL',
      dataSourceFieldMaydayCollections: 'コレクション',
      dataSourceFieldMaydayCollectionsTip:
        '任意。コレクションIDまたは名前をカンマ区切りで指定します。サブコレクションも含まれます。空欄の場合はすべてのコレクションを同期します。',
      dataSourceFieldMaydayLanguages: '言語',
      dataSourceFieldMaydayLanguagesTip:
        '任意。fr-fr や en-gb のような Mayday のロケールをカンマ区切りで指定します。空欄の場合は、公開済み記事があるすべての言語を同期します。',
      dataSourceFieldContent: 'コンテンツ',
      dataSourceFieldDatabase: 'データベース',
      dataSourceFieldSqlQuery: 'SQLクエリ',
      dataSourceFieldContentColumns: 'コンテンツ列',
      dataSourceFieldMetadataColumns: 'メタデータ列',
      dataSourceFieldIdColumn: 'ID列',
      dataSourceFieldTimestampColumn: 'タイムスタンプ列',
      dataSourceFieldProjectId: 'プロジェクトID',
      dataSourceFieldLocation: 'ロケーション',
      dataSourceFieldServiceAccountJson: 'サービスアカウントJSON',
      dataSourceFieldDatasetId: 'データセットID',
      dataSourceFieldTableId: 'テーブルID',
      dataSourceFieldMaxBytesBilled: '最大課金バイト数',
      dataSourceFieldJobTimeout: 'ジョブタイムアウト（ms）',
      dataSourceFieldPageSize: 'ページサイズ',
      dataSourceFieldUseQueryCache: 'クエリキャッシュを使う',
      dataSourceFieldBaseUrl: 'ベースURL',
      dataSourceFieldHttpMethod: 'HTTPメソッド',
      dataSourceFieldQueryParameters: 'クエリパラメータ',
      dataSourceFieldItemsPath: 'アイテムパス',
      dataSourceFieldIdField: 'IDフィールド',
      dataSourceFieldAuthType: '認証タイプ',
      dataSourceFieldApiKeyHeaderName: 'APIキーヘッダー名',
      dataSourceFieldApiKeyValue: 'APIキーの値',
      dataSourceFieldBearerToken: 'Bearerトークン',
      dataSourceFieldTokenUrl: 'トークンURL',
      dataSourceFieldScope: 'スコープ',
      dataSourceFieldClientAuthMethod: 'クライアント認証',
      dataSourceFieldTokenParams: '追加のトークンパラメータ',
      dataSourceFieldContentFields: 'コンテンツフィールド',
      dataSourceFieldMetadataFields: 'メタデータフィールド',
      dataSourceFieldPaginationType: 'ページネーションタイプ',
      dataSourceFieldStartPage: '開始ページ',
      dataSourceFieldOffsetParam: 'オフセットパラメータ',
      dataSourceFieldStartOffset: '開始オフセット',
      dataSourceFieldCursorParam: 'カーソルパラメータ',
      dataSourceFieldNextCursorJsonpath: '次カーソルのJSONPath',
      dataSourceFieldAdvancedSettings: '詳細設定',
      dataSourceFieldCustomHeaders: 'カスタムヘッダー（JSON）',
      dataSourceFieldLimitParam: 'リミットパラメータ',
      dataSourceFieldInitialCursor: '初期カーソル',
      dataSourceFieldMaxPages: '最大ページ数',
      dataSourceFieldRequestDelay: 'リクエスト間隔（秒）',
      dataSourceFieldPollTimestampField: 'ポーリング用タイムスタンプフィールド',
      dataSourceFieldRequestBody: 'リクエストボディ（POST）JSON',
      dataSourceFieldConfluenceUsername: 'Confluenceユーザー名',
      dataSourceFieldConfluenceAccessToken: 'Confluenceアクセストークン',
      dataSourceFieldWikiBaseUrl: 'WikiベースURL',
      dataSourceFieldIsCloud: 'クラウド版かどうか',
      dataSourceFieldIndexMode: 'インデックスモード',
      dataSourceFieldAzureDevOpsPat: 'Azure DevOpsパーソナルアクセストークン',
      dataSourceFieldAzureDevOpsBaseUrl: 'ベースURL',
      dataSourceFieldAzureDevOpsOrganization: 'Azure DevOps組織',
      dataSourceFieldAzureDevOpsRepositories: 'リポジトリ',
      dataSourceFieldAzureDevOpsContentTypes: 'コンテンツタイプ',
      dataSourceOptionOrganization: '組織',
      dataSourceOptionCode: 'コード',
      dataSourceOptionPullRequests: 'プルリクエスト',
      dataSourceOptionBoth: '両方',
      dataSourceFieldPageId: 'ページID',
      dataSourceFieldSpaceKey: 'スペースキー',
      dataSourceFieldIndexRecursively: '再帰的にインデックスする',
      dataSourceFieldJiraUserEmail: 'Jiraユーザーメールアドレス',
      dataSourceFieldJiraUsername: 'Jiraユーザー名',
      dataSourceFieldJiraBaseUrl: 'JiraベースURL',
      dataSourceFieldProjectKey: 'プロジェクトキー',
      dataSourceFieldCustomJql: 'カスタムJQL',
      dataSourceFieldAttachmentSizeLimit: '添付ファイルのサイズ上限（バイト）',
      dataSourceFieldLabelsToSkip: 'スキップするラベル',
      dataSourceFieldCommentEmailBlacklist: 'コメントメールブラックリスト',
      dataSourceFieldIncludeComments: 'コメントを含める',
      dataSourceFieldIncludeAttachments: '添付ファイルを含める',
      dataSourceFieldMode: 'モード',
      dataSourceFieldJiraApiToken: 'Jira APIトークン',
      dataSourceFieldJiraPassword: 'Jiraパスワード',
      dataSourceFieldUseScopedToken: 'スコープ付きトークンを使う',
      dataSourceFieldRegion: 'リージョン',
      dataSourceFieldPrefix: 'プレフィックス',
      dataSourceFieldAuthentication: '認証',
      dataSourceFieldAwsAccessKeyId: 'AWSアクセスキーID',
      dataSourceFieldAwsSecretAccessKey: 'AWSシークレットアクセスキー',
      dataSourceFieldRoleArn: 'ロールARN',
      dataSourceFieldAddressingStyle: 'アドレッシングスタイル',
      dataSourceFieldEndpointUrl: 'エンドポイントURL',
      dataSourceFieldSeafileServerUrl: 'SeaFileサーバーURL',
      dataSourceFieldSyncScope: '同期範囲',
      dataSourceFieldAccountApiToken: 'アカウントAPIトークン',
      dataSourceFieldIncludeSharedLibraries: '共有ライブラリを含める',
      dataSourceFieldLibraryToken: 'ライブラリトークン',
      dataSourceFieldLibraryId: 'ライブラリID',
      dataSourceFieldDirectoryPath: 'ディレクトリパス',
      dataSourceFieldBitbucketAccountEmail: 'Bitbucketアカウントメールアドレス',
      dataSourceFieldBitbucketApiToken: 'Bitbucket APIトークン',
      dataSourceFieldWorkspace: 'ワークスペース',
      dataSourceFieldRepositorySlugs: 'リポジトリスラッグ',
      dataSourceFieldProjects: 'プロジェクト',
      dataSourceIncludePullRequests: 'プルリクエストを含める',
      dataSourceIncludeMergeRequests: 'マージリクエストを含める',
      dataSourceIncludeIssues: 'Issueを含める',
      dataSourceIncludeCodeFiles: 'コードファイルを含める',
      dataSourceOptionAccountKey: 'アカウントキー',
      dataSourceOptionConnectionString: '接続文字列',
      dataSourceOptionSasToken: 'SASトークン',
      dataSourceOptionArticles: '記事',
      dataSourceOptionTickets: 'チケット',
      dataSourceOptionNone: 'なし',
      dataSourceOptionApiKeyHeader: 'APIキー（ヘッダー）',
      dataSourceOptionBearerToken: 'Bearerトークン',
      dataSourceOptionBasicAuth: 'Basic認証',
      dataSourceOptionOAuth2ClientCredentials:
        'OAuth 2.0 クライアントクレデンシャル',
      dataSourceOptionClientAuthBody: 'リクエストボディに認証情報を含める',
      dataSourceOptionClientAuthBasic: 'HTTP Basic',
      dataSourceOptionPage: 'ページ',
      dataSourceOptionOffset: 'オフセット',
      dataSourceOptionCursor: 'カーソル',
      dataSourceOptionEverything: 'すべて',
      dataSourceOptionSpace: 'スペース',
      dataSourceOptionCloud: 'クラウド',
      dataSourceOptionServer: 'サーバー',
      dataSourceOptionS3Compatible: 'S3互換',
      dataSourceOptionAccessKey: 'アクセスキー',
      dataSourceOptionIamRole: 'IAMロール',
      dataSourceOptionAssumeRole: 'ロールの引き受け',
      dataSourceOptionVirtualHostedStyle: '仮想ホスト型スタイル',
      dataSourceOptionPathStyle: 'パススタイル',
      dataSourceOptionEntireAccount: 'アカウント全体',
      dataSourceOptionSingleLibrary: '単一ライブラリ',
      dataSourceOptionSpecificDirectory: '特定のディレクトリ',
      dataSourceOptionRepositories: 'リポジトリ',
      dataSourceOptionProjects: 'プロジェクト',
      dataSourceOptionWorkspace: 'ワークスペース',
      dataSourceValidationFieldRequired: '{{label}}は必須です',
      dataSourceValidationMinOne: '{{label}}は1以上でなければなりません',
      dataSourceConfluenceEverythingTip:
        'この選択では、指定した認証情報でアクセスできるすべてのページがインデックスされます。',
      dataSourceS3AssumeRoleTip:
        '認証情報は不要です。環境のデフォルトロールを使用します。',
      dataSourceS3RoleArnTip: 'ロールは実行環境によって引き受けられます。',
      dataSourceS3RegionRequired: 'アクセスキー使用時はリージョンが必須です',
      dataSourceAzureAccountNameRequired:
        'アカウントキー認証ではアカウント名が必須です',
      dataSourceAzureAccountKeyRequired:
        'アカウントキー認証ではアカウントキーが必須です',
      dataSourceAzureConnectionStringRequired:
        '接続文字列認証では接続文字列が必須です',
      dataSourceAzureContainerUrlRequired:
        'SASトークン認証ではコンテナURLが必須です',
      dataSourceAzureSasTokenRequired:
        'SASトークン認証ではSASトークンが必須です',
      dataSourceAzureContainerNameRequired:
        'この認証モードではコンテナ名が必須です',
      dataSourceBigqueryDatasetIdRequired:
        'カスタムSQLクエリを使わない場合はデータセットIDが必須です',
      dataSourceBigqueryTableIdRequired:
        'カスタムSQLクエリを使わない場合はテーブルIDが必須です',
      dataSourceBigqueryQueryRequired:
        'SQLクエリを指定するか、データセットIDとテーブルIDの両方を指定してください',
      dataSourceSalesforceInstanceUrlInvalid:
        '有効なSalesforceドメイン（https://...salesforce.com）を入力してください',
      dataSourceSalesforceApiVersionInvalid:
        'APIバージョンは v59.0 のような形式で入力してください',
      dataSourcePruneFreq: 'プルーン頻度',
      dataSourceRefreshFreq: '更新頻度',
      dataSourceTimeoutSecs: 'タイムアウト（秒）',
      confluenceIsCloudTip:
        'Confluence Cloudインスタンスの場合はチェックし、Confluence Server/Data Centerの場合はチェックを外してください',
      confluenceWikiBaseUrlTip:
        'Confluenceインスタンスのベースとなる URL です（例: https://your-domain.atlassian.net/wiki）',
      confluenceSpaceKeyTip:
        '任意項目: 特定のスペースのみを同期対象にする場合はスペースキーを指定してください。空欄にするとアクセス可能なすべてのスペースが同期されます。複数指定する場合はカンマで区切ってください（例: DEV,DOCS,HR）',
      s3PrefixTip:
        'ファイルの取得元となるS3バケット内のフォルダパスを指定してください。\n例: general/v2/',
      S3CompatibleEndpointUrlTip:
        'S3互換のStorage Boxを使用する場合は必須です。S3互換のエンドポイントURLを指定してください。\n例: https://fsn1.your-objectstorage.com',
      S3CompatibleAddressingStyleTip:
        'S3互換のStorage Boxを使用する場合は必須です。S3互換のアドレッシングスタイルを指定してください。\n例: Virtual Hosted Style',
      addDataSourceModalTitle: '{{name}}コネクタを作成',
      deleteSourceModalTitle: 'データソースを削除',
      deleteSourceModalContent:
        '\n      <p>このデータソースのリンクを削除してもよろしいですか？</p>',
      deleteSourceModalConfirmText: '確認',
      errorMsg: 'エラーメッセージ',
      newDocs: '新規ドキュメント',
      timeStarted: '開始時刻',
      log: 'ログ',
      rssDescription:
        '公開されているRSSまたはAtomフィードに接続し、フィードのエントリをナレッジベースに同期します。',
      confluenceDescription:
        'Confluenceワークスペースと連携してドキュメントを検索します。',
      s3Description:
        'AWS S3バケットに接続し、保存されているファイルをインポート・同期します。',
      google_cloud_storageDescription:
        'Google Cloud Storageバケットに接続し、ファイルをインポート・同期します。',
      r2Description:
        'Cloudflare R2バケットに接続し、ファイルをインポート・同期します。',
      oci_storageDescription:
        'Oracle Cloud Object Storageバケットに接続し、ファイルをインポート・同期します。',
      discordDescription:
        'Discordサーバーと連携し、チャットデータへのアクセスと分析を行います。',
      notionDescription:
        'Notionのページとデータベースを同期し、ナレッジ検索に利用します。',
      google_driveDescription:
        'OAuthでGoogle Driveに接続し、特定のフォルダやドライブを同期します。',
      gmailDescription: 'OAuthでGmailに接続し、メールを同期します。',
      webdavDescription: 'WebDAVサーバーに接続してファイルを同期します。',
      webdavRemotePathTip:
        '任意項目: WebDAVサーバー上のフォルダパスを指定してください（例: /Documents）。空欄にするとルートから同期します。',
      webdavCaCertPathTip:
        '任意：RAGFlowコンテナ内にマウントされたCA証明書バンドルのパス。',
      google_driveTokenTip:
        'OAuthヘルパーまたはGoogle Cloud Consoleで生成したOAuthトークンのJSONをアップロードしてください。「installed」または「web」アプリケーションのclient_secret JSONをアップロードすることもできます。初回同期時は、OAuthの同意を完了するためブラウザウィンドウが開きます。JSONにリフレッシュトークンが既に含まれている場合は、自動的に再利用されます。',
      google_drivePrimaryAdminTip:
        '同期対象のDriveコンテンツにアクセス権を持つメールアドレスです',
      zendeskDescription:
        'Zendeskに接続し、チケットや記事などのコンテンツを同期します。',
      maydayDescription:
        'Maydayナレッジベースを接続して、カスタマーサービス記事とコレクションを同期します。',
      zoteroDescription:
        'Zoteroライブラリを接続して、論文や参考文献のPDF添付ファイルを同期します。',
      dataSourceFieldZoteroUserId: 'ZoteroユーザーID',
      dataSourceFieldZoteroApiKey: 'Zotero APIキー',
      dataSourceFieldZoteroStorageMode: '添付ファイルの保存先',
      dataSourceOptionZoteroCloudStorage: 'Zoteroクラウド',
      dataSourceOptionZoteroWebdav: 'WebDAV',
      dataSourceFieldZoteroWebdavPassword: 'WebDAVパスワード',
      zoteroUserIdTip:
        'https://www.zotero.org/settings/keys に表示される数値のZoteroユーザーID。',
      zoteroApiKeyTip:
        'https://www.zotero.org/settings/keys でライブラリへのアクセス権を持つ個人用APIキーを作成してください。',
      zoteroStorageModeTip:
        'Web API経由でファイルをダウンロードする場合はZoteroクラウドを、添付ファイルが自分のWebDAVサーバーにある場合はWebDAVを選択してください。',
      zoteroWebdavUrlTip:
        'WebDAVサーバーのHTTPS URL。Zoteroクラウドストレージにはホスト型のWebDAVエンドポイントはありません。',
      zoteroWebdavUrlRequired:
        '添付ファイルの保存先がWebDAVの場合、WebDAVサーバーURLは必須です。',
      dataSourceFieldZoteroWebdavUsername: 'WebDAVユーザー名',
      zoteroWebdavUsernameTip:
        'WebDAV Basic認証のユーザー名。ZoteroユーザーIDとは異なる場合が多いです。',
      zoteroWebdavUsernameRequired:
        '添付ファイルの保存先がWebDAVの場合、WebDAVユーザー名は必須です。',
      zoteroWebdavPasswordTip:
        'Zoteroのストレージ設定で発行したWebDAVパスワード（Zoteroアカウントのパスワードではありません）。',
      zoteroWebdavPasswordRequired:
        '添付ファイルの保存先がWebDAVの場合、WebDAVパスワードは必須です。',
      google_driveMyDriveEmailsTip:
        '「マイドライブ」の内容をインデックス対象にするメールアドレスをカンマ区切りで指定してください（プライマリ管理者を含めてください）。',
      google_driveSharedFoldersTip:
        'クロール対象のGoogle Driveフォルダのリンクをカンマ区切りで指定してください。',
      gmailPrimaryAdminTip:
        'Gmail / Workspaceへのアクセス権を持つプライマリ管理者のメールアドレスです。ドメイン内のユーザー一覧の取得と、デフォルトの同期アカウントとして使用されます。',
      gmailTokenTip:
        'Google Consoleで生成したOAuthのJSONをアップロードしてください。クライアント認証情報のみが含まれている場合は、一度ブラウザベースの検証を実行して長期間有効なリフレッシュトークンを発行してください。',
      dropboxDescription:
        'Dropboxに接続し、選択したアカウントのファイルとフォルダを同期します。',
      teamsDescription:
        'Microsoft Graph経由でMicrosoft Teamsに接続し、チャネルの投稿と返信を同期します。',
      teamsTenantIdTip:
        'Azure ADのテナントIDです。Team.ReadBasic.AllおよびChannelMessage.Read.Allのアプリケーション権限（管理者の同意）を持つアプリが必要です。',
      slackDescription:
        'Slackワークスペースに接続し、チャネルのメッセージとスレッドを同期します。',
      slackBotTokenTip:
        'Slackボットユーザーのユーザー OAuthトークンです（xoxb- で始まります）。アプリにはchannels:read、channels:history、users:readのスコープが必要です。',
      slackChannelsTip:
        '任意項目: 同期するチャネル名を指定してください（例: general）。空欄にするとアクセス可能なすべてのチャネルが同期されます。',
      sharepointDescription:
        'Microsoft Graph経由でSharePointサイトに接続し、ドキュメントライブラリを同期します。',
      sharepointSiteUrlTip:
        'インデックス対象のSharePointサイトの完全なURLです（例: https://contoso.sharepoint.com/sites/MySite）。Sites.Read.AllおよびFiles.Read.Allのアプリケーション権限（管理者の同意）を持つAzure ADアプリが必要です。',
      azureDevOpsPatTip:
        'Code（読み取り）スコープを持つパーソナルアクセストークン。',
      azureDevOpsBaseUrlTip:
        'Azure DevOpsインスタンスのベースURL（例：https://dev.azure.com、Azure DevOps Server／閉域網の場合は http://tfs.corp.local:8080/tfs）。省略すると https://dev.azure.com が使われます。',
      azureDevOpsOrganizationTip:
        '組織名（例：「contoso」）、プロジェクトコレクション名（例：「DefaultCollection」）、またはセルフホスト型Azure DevOps ServerのコレクションURL全体を指定します。',
      azureDevOpsProjectsTip:
        'チームプロジェクト名をカンマ区切りで指定します。例：Project1,Project2',
      azureDevOpsRepositoriesTip:
        'リポジトリをカンマ区切りで指定します。同名のリポジトリを区別するには project/repo の形式で指定してください。',
      azureDevOpsOrganizationScopeTip:
        'この組織内でトークンから参照できるすべてのリポジトリがインデックスされます。',
      azureDevOpsContentTypesTip:
        'インデックス対象を選択します：ソースファイル、プルリクエスト、または両方。',
      sitemapDescription:
        '公開されている sitemap.xml を接続し、記載されたウェブページと PDF ドキュメントをナレッジベースに同期します。',
      sitemapUrlTip:
        'クロール対象の sitemap.xml またはサイトマップインデックスのURL。例：https://example.com/sitemap.xml。サイトマップインデックスは最大5階層まで再帰的にたどります。',
      sitemapUrlFilterTip:
        '任意の正規表現。マッチしたURLのみがインデックスされます。例：^https://example\\.com/docs/ とするとサイトの特定セクションに同期を制限できます。',
      sitemapFollowPdfLinksTip:
        'クロールしたHTMLページからリンクされたPDFファイルもインデックスします。',
      sitemapRestrictPdfToDomainTip:
        'サイトマップと同じドメインでホストされたPDFリンクのみをたどります。',
      sitemapUserAgentTip:
        'すべてのリクエストに付けるUser-Agentヘッダー。空欄の場合は RAGFlow-SitemapConnector/1.0 を使用します。',
      sitemapBatchSizeTip: 'バッチごとに取得してRAGFlowへ送るページ数。',
      azure_devopsDescription:
        'Azure DevOps に接続し、リポジトリのファイルとプルリクエストを同期します。',
      bitbucketDescription: 'Bitbucketに接続し、PRの内容を同期します。',
      bitbucketTopWorkspaceTip:
        'インデックス対象のBitbucketワークスペースです（例: https://bitbucket.org/atlassian/workspace の「atlassian」）。',
      bitbucketRepositorySlugsTip:
        'リポジトリのスラッグをカンマ区切りで指定してください。例: repo-one,repo-two',
      bitbucketProjectsTip:
        'プロジェクトキーをカンマ区切りで指定してください。例: PROJ1,PROJ2',
      bitbucketWorkspaceTip:
        'このコネクタはワークスペース内のすべてのリポジトリをインデックスします。',
      boxDescription: 'Boxドライブに接続し、ファイルとフォルダを同期します。',
      githubDescription:
        'GitHubに接続し、検索用にプルリクエストとIssueを同期します。',
      airtableDescription:
        'Airtableに接続し、指定したワークスペース内の指定テーブルからファイルを同期します。',
      gitlabDescription:
        'GitLabに接続し、リポジトリ、Issue、マージリクエスト、関連ドキュメントを同期します。',
      asanaDescription:
        'Asanaに接続し、指定したワークスペースからファイルを同期します。',
      imapDescription:
        'IMAPメールボックスに接続し、ナレッジ検索用にメールを同期します。',
      dropboxAccessTokenTip:
        'Dropbox App Consoleで、files.metadata.read、files.content.read、sharing.readのスコープを持つ長期間有効なアクセストークンを生成してください。',
      moodleDescription:
        'Moodle LMSに接続し、コースコンテンツ、フォーラム、リソースを同期します。',
      moodleUrlTip:
        'Moodleインスタンスのベース URLです（例: https://moodle.university.edu）。/webservice や /login は含めないでください。',
      moodleTokenTip:
        'Moodleでウェブサービストークンを生成してください: サイト管理 → サーバー → ウェブサービス → トークンの管理から行えます。同期したいコースにユーザーが登録されている必要があります。',
      seafileDescription:
        'SeaFileサーバーに接続し、ライブラリ内のファイルとドキュメントを同期します。',
      seafileUrlTip:
        'プロトコルを含むSeaFileサーバーの完全なURLです。例: https://seafile.example.com - 末尾のスラッシュやドメイン以降のパスは含めないでください。',
      seafileAccountScopeTip:
        '以下のAccount API Tokenでアクセス可能なすべてのライブラリを同期します。',
      seafileTokenPanelHeading: '以下のいずれかの認証方法を指定してください:',
      seafileTokenPanelAccountBullet:
        '- すべてのライブラリへのアクセス権を付与します。',
      seafileTokenPanelLibraryBullet:
        '— 単一のライブラリのみに限定されます（より安全です）。',
      seafileValidationAccountTokenRequired:
        '「アカウント全体」スコープではAccount API Tokenが必須です',
      seafileValidationTokenRequired:
        'Account API TokenまたはLibrary Tokenのいずれかを指定してください',
      seafileValidationLibraryIdRequired: 'Library IDは必須です',
      seafileValidationDirectoryPathRequired: 'Directory Pathは必須です',
      seafileSyncScopeTip:
        '同期対象の範囲を制御します: (1) アカウント全体 - トークンがアクセス可能なすべてのライブラリを同期します。Account API Tokenが必要です。(2) 単一ライブラリ - 特定の1つのライブラリ内のすべてのファイルを同期します。Library ID、およびAccount API TokenまたはLibrary API Tokenのいずれかが必要です。(3) 特定のディレクトリ - ライブラリ内の特定のフォルダ内のファイルのみを同期します。Library ID、そのライブラリ内のフォルダパス、およびAccount API TokenまたはLibrary API Tokenのいずれかが必要です。',
      seafileTokenTip:
        'アカウントレベルのSeaFile APIトークンです。アカウントからアクセス可能なすべてのライブラリへのアクセス権を付与します。同期範囲が「アカウント全体」の場合は必須です。「単一ライブラリ」または「特定のディレクトリ」の場合は、このトークンの代わりにLibrary API Tokenを使用することもできます。',
      seafileRepoTokenTip:
        '特定の1つのライブラリのみへのアクセス権を付与する、ライブラリ単位のAPIトークンです。「単一ライブラリ」および「特定のディレクトリ」の同期範囲では、Account API Tokenの代わりに使用できます。',
      seafileRepoIdTip:
        '同期したいSeaFileライブラリの一意の識別子（UUID）です。SeaFileのWebインターフェースでライブラリを開いた際のブラウザのアドレスバーで確認できます。例: 7a9e1b3c-4d5f-6a7b-8c9d-0e1f2a3b4c5d。同期範囲が「単一ライブラリ」または「特定のディレクトリ」の場合は必須です。',
      seafileSyncPathTip:
        '上記のLibrary IDで指定したライブラリ内で同期するフォルダの絶対パスです。スラッシュ（/）から始まる必要があります。このパス配下のすべてのファイルとサブフォルダが再帰的に対象となります。例: /Documents/Reports。重要: フォルダは指定したライブラリ内に存在している必要があります。ライブラリ外のパスはサポートされていません。同期範囲が「特定のディレクトリ」の場合にのみ使用されます。',
      seafileIncludeSharedTip:
        '有効にすると、他のユーザーから共有されたライブラリも同期対象に含まれます。無効にすると、自分のアカウントが所有するライブラリのみが同期されます。同期範囲が「アカウント全体」の場合にのみ適用されます。',
      seafileBatchSizeTip:
        '同期時に1バッチあたりで処理・返却されるドキュメント数です。小さい値にするとメモリ使用量は減りますが、全体の処理は遅くなる場合があります。デフォルト: 100。',
      jiraDescription:
        'Jiraワークスペースに接続し、Issue、コメント、添付ファイルを同期します。',
      jiraBaseUrlTip:
        'Jiraサイトのベース URLです（例: https://your-domain.atlassian.net）。',
      jiraProjectKeyTip:
        '任意項目: 同期対象を単一のプロジェクトキーに限定します（例: ENG）。',
      jiraJqlTip:
        '任意のJQLフィルタです。空欄にするとプロジェクト/期間フィルタに従います。',
      jiraBatchSizeTip:
        '1バッチあたりにJiraへリクエストするIssueの最大数です。',
      jiraCommentsTip:
        '生成されるMarkdownドキュメントにJiraのコメントを含めます。',
      jiraAttachmentsTip:
        '同期時に添付ファイルを個別のドキュメントとしてダウンロードします。',
      jiraAttachmentSizeTip:
        'このバイト数を超える添付ファイルはスキップされます。',
      jiraLabelsTip: 'インデックス時にスキップするラベルです（カンマ区切り）。',
      jiraBlacklistTip:
        '投稿者のメールアドレスがこれらの項目に一致するコメントは無視されます。',
      jiraScopedTokenTip:
        'スコープ付きのAtlassianトークン（api.atlassian.com）を使用する場合に有効にしてください。',
      jiraEmailTip: 'Jiraアカウント/APIトークンに紐づくメールアドレスです。',
      jiraTokenTip:
        'https://id.atlassian.com/manage-profile/security/api-tokens で生成したAPIトークンです。',
      jiraPasswordTip:
        'Jira Server/Data Center環境向けの任意のパスワードです。',
      mysqlDescription:
        'MySQLデータベースに接続し、SQLクエリでテーブルからデータを同期します。',
      mysqlQueryTip:
        'データベースからデータを抽出するSQLクエリです（例: SELECT * FROM products WHERE status = "active"）。',
      mysqlContentColumnsTip:
        'ベクトル化のためにドキュメントの内容として結合するカラム名をカンマ区切りで指定してください。',
      mysqlMetadataColumnsTip:
        'ドキュメントのメタデータとして保存するカラム名をカンマ区切りで指定してください（ベクトル化はされませんが検索可能です）。',
      mysqlIdColumnTip:
        'ドキュメントの一意なIDとして使用するカラムです。指定しない場合は、内容のハッシュ値が使用されます。',
      mysqlTimestampColumnTip:
        '差分同期に使用する日時/タイムスタンプのカラムです。前回の同期以降に変更された行のみが取得されます。',
      mysqlFileExtensionTip:
        'このソースから同期されるドキュメントに使う拡張子（デフォルト：.txt）。各行は1ファイルとして保存されるため、.html や .md に設定する場合は、純粋なHTMLまたはMarkdownのコンテンツ列のみを選択してください。',
      postgresqlDescription:
        'PostgreSQLデータベースに接続し、SQLクエリでテーブルからデータを同期します。',
      postgresqlQueryTip:
        "データベースからデータを抽出するSQLクエリです（例: SELECT * FROM products WHERE status = 'active'）。",
      postgresqlContentColumnsTip:
        'ベクトル化のためにドキュメントの内容として結合するカラム名をカンマ区切りで指定してください。',
      postgresqlMetadataColumnsTip:
        'ドキュメントのメタデータとして保存するカラム名をカンマ区切りで指定してください（ベクトル化はされませんが検索可能です）。',
      postgresqlIdColumnTip:
        'ドキュメントの一意なIDとして使用するカラムです。指定しない場合は、内容のハッシュ値が使用されます。',
      postgresqlTimestampColumnTip:
        '差分同期に使用する日時/タイムスタンプのカラムです。前回の同期以降に変更された行のみが取得されます。',
      postgresqlFileExtensionTip:
        'このソースから同期されるドキュメントに使う拡張子（デフォルト：.txt）。各行は1ファイルとして保存されるため、.html や .md に設定する場合は、純粋なHTMLまたはMarkdownのコンテンツ列のみを選択してください。',
      bigqueryDescription:
        'Google BigQueryに接続し、テーブルまたはカスタムのGoogleSQLクエリから行を同期します。',
      bigqueryProjectIdTip:
        'クエリジョブの実行元となるGCPプロジェクトです（例: my-gcp-project）。',
      bigqueryLocationTip:
        'クライアントおよびクエリジョブのデフォルトのロケーションです（USやEUなど）。空欄にするとBigQueryが自動的に推測します。',
      bigqueryServiceAccountJsonTip:
        'BigQueryへのアクセス権を持つサービスアカウントキーのJSONです。キーファイルの内容全体を貼り付けてください。',
      bigqueryDatasetIdTip:
        'テーブルモード用のデータセットIDです。SQLクエリを指定しない場合、Table IDとあわせて必須です。',
      bigqueryTableIdTip:
        'テーブルモード用のテーブルIDです。SQLクエリを指定しない場合、Dataset IDとあわせて必須です。',
      bigqueryQueryTip:
        'カスタムのGoogleSQLクエリです。Dataset IDおよびTable IDより優先されます。標準SQLのみ使用できます。',
      bigqueryContentColumnsTip:
        'ベクトル化のためにドキュメントの内容として結合するカラム名をカンマ区切りで指定してください。',
      bigqueryMetadataColumnsTip:
        'ドキュメントのメタデータとして保存するカラム名をカンマ区切りで指定してください（ベクトル化はされませんが検索可能です）。',
      bigqueryIdColumnTip:
        'ドキュメントの一意なIDとして使用するカラムです。指定しない場合は、内容のハッシュ値が使用されます。',
      bigqueryTimestampColumnTip:
        '差分同期に使用するタイムスタンプ、日時、日付、または数値型のカラムです。前回の同期より新しい行のみが取得されます。',
      bigqueryMaximumBytesBilledTip:
        'すべてのクエリジョブに適用される、バイト単位のコスト上限です。デフォルトは1 GiBです。',
      bigqueryJobTimeoutMsTip:
        'クエリジョブごとの任意のタイムアウト時間です（ミリ秒単位）。',
      rest_apiDescription:
        '柔軟な設定ベースのコネクタを使用して、任意のREST APIエンドポイントをデータソースとして接続します。',
      xquikDescription:
        'XquikでXの投稿を検索し、一致した投稿をナレッジベースに同期します。',
      xquikApiKeyTip:
        'Xquik APIキーを作成し、このパスワード欄にのみ保存してください。',
      xquikQueryTip:
        'キーワード、ハッシュタグ、または from:username のようなX検索演算子が使えます。',
      xquikPageSizeTip:
        'APIの1ページあたりにリクエストする投稿の最大数。返された投稿1件につき1 Xquikクレジットを消費します。',
      xquikMaxPagesTip:
        'API使用量を抑えるため、各同期はこのページ数で停止します。',
      xquikPageSizeValidation:
        '1ページあたりの投稿数は1から10000の範囲で指定してください。',
      xquikMaxPagesValidation:
        '最大ページ数は1から1000の範囲で指定してください。',
      onedriveDescription:
        'OneDriveまたはOneDrive for Businessに接続し、Microsoft Graphの差分クエリでファイルとフォルダをインデックスします。',
      onedriveTenantIdTip:
        'Microsoft 365組織のAzure Active DirectoryテナントID（ディレクトリID）です。',
      onedriveClientIdTip:
        'Files.Read.All権限を持つAzure ADアプリ登録のアプリケーション（クライアント）IDです。',
      onedriveClientSecretTip:
        'Azure ADアプリ登録で生成したクライアントシークレットの値です。',
      onedriveFolderPathTip:
        'インデックス対象を限定する任意のサブフォルダパスです（例: /Documents/Reports）。空欄にするとドライブ全体がインデックスされます。',
      outlookDescription:
        'Outlook / Microsoft 365のメールボックスに接続し、Microsoft Graphの差分クエリでメッセージをインデックスします。',
      outlookTenantIdTip:
        'Microsoft 365組織のAzure Active DirectoryテナントID（ディレクトリID）です。',
      outlookClientIdTip:
        'Mail.Read権限を持つAzure ADアプリ登録のアプリケーション（クライアント）IDです。',
      outlookClientSecretTip:
        'Azure ADアプリ登録で生成したクライアントシークレットの値です。',
      outlookFolderTip:
        '同期するメールフォルダです（例: inbox、sentitems、archive）。デフォルトはinboxです。',
      outlookUserIdsTip:
        '同期するメールボックスのUPNまたはオブジェクトIDをカンマ区切りで指定してください。空欄にするとテナント内のすべてのメールボックスが同期されます（User.Read.Allが必要です）。',
      salesforceDescription:
        'Salesforce組織に接続し、SOQLによる差分同期でCRMレコード（取引先、取引先責任者、商談、ケース、Knowledge記事）をインデックスします。',
      salesforceInstanceUrlTip:
        'Salesforce組織のURLです（例: https://your-domain.my.salesforce.com）。末尾にスラッシュは付けないでください。',
      salesforceClientIdTip:
        'Client Credentials Flowが有効でapiスコープを持つConnected AppのConsumer Keyです。',
      salesforceClientSecretTip:
        'クライアントクレデンシャル認証に使用するConnected AppのConsumer Secretです。',
      salesforceObjectsTip:
        'インデックス対象のSObject API名をカンマ区切りで指定してください。デフォルトはAccount、Contact、Opportunity、Case、Knowledge__kavです。',
      salesforceApiVersionTip:
        'Salesforce REST APIのバージョンです（例: v59.0）。組織がサポートするバージョンを使用してください。',
      azure_blobDescription:
        'Azure Blob StorageコンテナのBlobをナレッジベースにインデックスします。アカウントキー、接続文字列、SASトークンによる認証に対応しています。変更のないBlobはETagによる指紋照合でスキップされます。',
      azureBlobAuthModeTip:
        '認証方法を選択してください。Account KeyおよびConnection Stringにはcontainer_nameが必要です。SAS Tokenにはcontainer_urlとsas_tokenが必要です。',
      azureBlobAccountNameTip:
        'Azureストレージアカウント名です（例: mystorageaccount）。account-key認証では必須です。',
      azureBlobAccountKeyTip:
        'ストレージアカウントのアクセスキーです（Base64エンコード）。account-key認証では必須です。',
      azureBlobConnectionStringTip:
        'Azure Storageの完全な接続文字列です（DefaultEndpointsProtocol=https;AccountName=...;...）。connection-string認証では必須です。',
      azureBlobContainerUrlTip:
        'コンテナの完全なHTTPS URLです（例: https://account.blob.core.windows.net/container）。SAS-token認証では必須です。',
      azureBlobSasTokenTip:
        'SASのクエリ文字列です（先頭の「?」は含めません）。SAS-token認証では必須です。',
      azureBlobContainerNameTip:
        'インデックス対象のコンテナ名です。account-key認証およびconnection-string認証では必須です。',
      azureBlobPrefixTip:
        'インデックス対象を仮想フォルダに限定する任意のBlob名プレフィックスです（例: documents/reports/）。空欄にするとコンテナ全体がインデックスされます。',
      restApiQueryParamsTip:
        'URLのクエリパラメータとして送信するKey=valueのペアです（1行に1つ）。URLにパラメータを埋め込む代わりにこちらを使用してください。',
      restApiHeadersTip:
        'すべてのリクエストに追加で送信するHTTPヘッダーの任意のJSONオブジェクトです。',
      restApiItemsPathTip:
        'レスポンス内のアイテム配列を指すフィールド名またはJSONPathです。空欄にすると自動検出を試みます（「items」「results」「data」など）。',
      restApiIdFieldTip:
        '各アイテム内で、安定したドキュメントIDの生成に使用するフィールドパスです。空欄にすると内容のハッシュから自動生成されます。',
      restApiContentFieldsTip:
        'ドキュメントの内容として連結するアイテムのフィールドをカンマ区切りで指定してください。',
      restApiMetadataFieldsTip:
        'メタデータとして保存するアイテムのフィールドをカンマ区切りで指定してください。',
      restApiNextCursorPathTip:
        'APIレスポンス内の次ページカーソルを指すJSONPath式です。',
      restApiPollTimestampFieldTip:
        '差分同期に使用する、各アイテム内の最終更新日時を表すフィールドパスです。',
      restApiRequestBodyTip:
        'POSTリクエストで送信する任意のJSONボディです。クエリパラメータやページネーションとあわせて使用します。',
      restApiRequestDelayTip:
        '連続するページリクエストの間の待機時間です（秒単位）。APIのレート制限を回避するのに役立ちます。無効にする場合は0を指定してください。',
      restApiValidationApiKeyRequired:
        'Auth TypeがAPI Key (Header)の場合、APIキーは必須です。',
      restApiValidationApiKeyHeaderNameRequired:
        'Auth TypeがAPI Key (Header)の場合、APIキーのヘッダー名は必須です。',
      restApiValidationBearerTokenRequired:
        'Auth TypeがBearer Tokenの場合、Bearerトークンは必須です。',
      restApiValidationBasicUsernameRequired:
        'Auth TypeがBasic Authの場合、ユーザー名は必須です。',
      restApiValidationBasicPasswordRequired:
        'Auth TypeがBasic Authの場合、パスワードは必須です。',
      restApiValidationTokenUrlRequired:
        '認証タイプがOAuth 2.0クライアントクレデンシャルの場合、トークンURLは必須です。',
      restApiValidationClientIdRequired:
        '認証タイプがOAuth 2.0クライアントクレデンシャルの場合、クライアントIDは必須です。',
      restApiValidationClientSecretRequired:
        '認証タイプがOAuth 2.0クライアントクレデンシャルの場合、クライアントシークレットは必須です。',
      restApiTokenUrlTip:
        'OAuth 2.0のトークンエンドポイント。RAGFlowはここでクライアントIDとシークレットをアクセストークンと交換し、有効期限が切れる前に新しいトークンをリクエストします。トークンURLとベースURLはHTTPSである必要があります。',
      restApiScopeTip:
        'アクセストークンと一緒にリクエストする任意のスコープ（スペース区切り）。',
      restApiTokenParamsTip:
        'audience のような追加のトークンリクエストパラメータを key=value 形式で1行に1つずつ指定します（任意）。',
      restApiTestConnection: '接続テスト',
      restApiTestSuccess: 'REST APIコネクタの検証に成功しました。',
      restApiTestFailed:
        'REST APIコネクタの検証に失敗しました。設定とログを確認してください。',
      dataSourceCategories: {
        knowledgeAndLearning: '知識と学習',
        fileStorage: 'ファイルストレージ',
        objectStorage: 'オブジェクトストレージ',
        messagingAndEmail: 'メッセージとメール',
        developmentAndProjectManagement: '開発とプロジェクト管理',
        businessApplications: 'ビジネスアプリケーション',
        databasesAndApis: 'データベースとAPI',
        webAndSocial: 'Webとソーシャル',
        other: 'その他',
      },
      dataSourceTestConnection: '接続テスト',
      dataSourceTestSuccess: 'データソースの接続確認に成功しました。',
      dataSourceTestFailed:
        'データソースの接続確認に失敗しました。設定とログを確認してください。',
      availableSourcesDescription: '追加するデータソースを選択してください',
      availableSources: '利用可能なソース',
      datasourceDescription: 'データソースと接続を管理します',
      chatChannels: 'チャットチャネル',
      chatChannelsDescription: 'チャットチャネルのボットと認証情報を管理します',
      channelEmptyTip:
        'チャットチャンネルはまだ追加されていません。以下から選択して接続してください。',
      availableChannels: '利用可能なチャンネル',
      availableChannelsDescription:
        '追加するチャットチャンネルを選択してください',
      addChannelModalTitle: '{{name}}ボットを追加',
      editChannelModalTitle: '{{name}}ボットを編集',
      deleteChannelModalTitle: 'チャットチャンネルを削除',
      deleteChannelModalContent:
        'このチャットチャンネルボットを削除してもよろしいですか?この操作は取り消せません。',
      connectDialog: 'アシスタントを接続',
      connectDialogTitle: '{{name}}をアシスタントに接続',
      selectDialog: 'アシスタントを選択',
      connectDialogTip:
        'このチャンネルで受信したメッセージには、接続されたアシスタントが応答します。選択を解除すると接続が解除されます。',
      notConnected: 'アシスタントが接続されていません',
      chatChannelAssistant: 'チャットアシスタント',
      chatChannelAgent: 'エージェント',

      chatChannelDesc: {
        clickclack: 'ClickClackボットを接続',
        discord: 'Discordボットを接続',
        dingtalk: 'DingTalkボットを接続',
        feishu: 'Feishu / Larkボットを接続',
        googlechat: 'Google Chatボットを接続',
        irc: 'IRCサーバーに接続',
        line: 'LINEメッセージングボットを接続',
        matrix: 'Matrixボットを接続',
        mattermost: 'Mattermostボットを接続',
        msteams: 'Microsoft Teamsボットを接続',
        nextcloud_talk: 'Nextcloud Talkボットを接続',
        nostr: 'Nostrボットを接続',
        qqbot: 'QQボットを接続',
        slack: 'Slackボットを接続',
        synology_chat: 'Synology Chatボットを接続',
        telegram: 'Telegramボットを接続',
        tlon: 'Tlon (Urbit) ボットを接続',
        twitch: 'Twitchチャットボットを接続',
        wecom: 'WeComボットを接続',
        whatsapp: 'WhatsAppボットを接続 (QRペアリング)',
        yuanbao: 'Tencent Yuanbaoボットを接続',
        zalo: 'Zaloボットを接続',
        zalouser: '個人のZaloアカウントを接続',
      },

      save: '保存',
      search: '検索',
      availableModels: '利用可能なモデル',
      modelTypeFilter: 'モデルタイプで絞り込む',
      recommended: 'おすすめ',
      settings: '設定',
      avatarTip: 'これはプロフィールに表示されます。',
      systemModelDescription: '開始する前にこれらの設定を完了してください',
      dataSources: 'データソース',
      usernameMaxLength: '名前は{{max}}文字以内で入力してください。',
      usernameInvalidCharacters:
        "名前には英数字、スペース、および . _ ' - のみ使用できます",
      changePassword: 'パスワードを変更',
      openaiBaseUrlPlaceholder: 'https://api.openai.com/v1',
      anthropicBaseUrlPlaceholder: 'https://api.anthropic.com/v1',
      siliconflowBaseUrlPlaceholder: 'https://api.siliconflow.cn/v1',
      groupId: 'グループID',
      providerOrder: 'プロバイダーの順序',
      paddleocrApiUrl: 'PaddleOCR API URL',
      paddleocrApiUrlMessage: 'PaddleOCR API URLを入力してください!',
      paddleocrApiUrlPlaceholder:
        '例: https://paddleocr-server.com/layout-parsing',
      paddleocrAccessToken: 'AI Studioアクセストークン',
      paddleocrAccessTokenMessage: 'PaddleOCR APIのアクセストークン',
      paddleocrAccessTokenPlaceholder: 'AI Studioのトークン',
      paddleocrAlgorithm: 'PaddleOCRアルゴリズム',
      paddleocrAlgorithmMessage: 'PaddleOCRアルゴリズムを選択してください',
      paddleocrSelectAlgorithm: 'アルゴリズムを選択',
      mineruApiserver: 'MinerU APIサーバー',
      mineruApiserverMessage: 'MinerU APIサーバーのURLを入力してください!',
      mineruApiserverPlaceholder: '例: http://host.docker.internal:9987',
      unlimitedOcrServerUrl: 'Unlimited-OCR-2 サーバーURL',
      unlimitedOcrServerUrlMessage:
        'Unlimited-OCR-2 サーバーURLを入力してください！',
      unlimitedOcrServerUrlPlaceholder: '例: http://127.0.0.1:18000',
      mineruApiToken: 'MinerU APIトークン',
      mineruApiTokenPlaceholder: 'mineru.net のAPI管理で発行したトークン',
      mineruApiTokenTip:
        '設定すると、RAGFlowは公式の高精度API（/api/v4、vlmを含む）を使用します。空欄の場合はログイン不要のエージェントAPIを使用します。セルフホストのMinerUサーバーでは不要です。',
      mineruOutputDir: 'MinerU出力ディレクトリ',
      mineruOutputDirMessage: 'MinerUの出力ディレクトリを入力してください!',
      mineruOutputDirPlaceholder: '/tmp/mineru',
      mineruBackend: 'MinerUバックエンド',
      mineruBackendMessage: 'MinerUバックエンドを選択してください!',
      mineruSelectBackend: '処理バックエンドを選択',
      mineruServerUrl: 'MinerUサーバーURL',
      mineruServerUrlMessage: 'MinerUサーバーURLを入力してください!',
      mineruServerUrlPlaceholder: '例: http://your-vllm-server:30000',
      mineruDeleteOutput: '出力ファイルを削除',
      mineruDeleteOutputMessage: '出力ファイル削除の値が無効です',
      opendataloaderApiserver: 'OpenDataLoader APIサーバー',
      opendataloaderApiserverMessage:
        'OpenDataLoader APIサーバーを入力してください!',
      opendataloaderApiserverPlaceholder:
        'http://your-opendataloader-service:9383',
      default: 'デフォルト',
      empty: 'データがありません',
      docLink: 'ドキュメントリンク',
      addInstance: 'インスタンスを追加',
      addInstanceText: 'インスタンスを追加',
      noInstancesConfigured: 'インスタンスはまだ設定されていません。',
      saveAll: 'すべて保存',
      editInstanceName: 'インスタンス名を編集',
      models: 'モデル',
      instanceName: 'インスタンス名',
      instanceNameMessage: 'インスタンス名を入力してください!',
      instanceNameTip:
        '同一プロバイダー内でこのインスタンスを識別するための一意な名前です。',
      instanceNamePlaceholder: 'インスタンス名を入力してください',
      instanceNameExists: 'インスタンス名は既に存在します',
      noChangesToSave: '保存する変更はありません',
      deleteInstance: 'インスタンスを削除',
      'us-east-2': '米国東部 (オハイオ)',
      'us-west-1': '米国西部 (北カリフォルニア)',
      'af-south-1': 'アフリカ (ケープタウン)',
      'ap-east-1': 'アジアパシフィック (香港)',
      'ap-south-2': 'アジアパシフィック (ハイデラバード)',
      'ap-southeast-3': 'アジアパシフィック (ジャカルタ)',
      'ap-southeast-5': 'アジアパシフィック (マレーシア)',
      'ap-southeast-4': 'アジアパシフィック (メルボルン)',
      'ap-south-1': 'アジアパシフィック (ムンバイ)',
      'ap-northeast-3': 'アジアパシフィック (大阪)',
      'ap-northeast-2': 'アジアパシフィック (ソウル)',
      'ap-east-2': 'アジアパシフィック (台北)',
      'ap-southeast-7': 'アジアパシフィック (タイ)',
      'ca-central-1': 'カナダ (中部)',
      'ca-west-1': 'カナダ西部 (カルガリー)',
      'eu-west-1': '欧州 (アイルランド)',
      'eu-west-2': '欧州 (ロンドン)',
      'eu-south-1': '欧州 (ミラノ)',
      'eu-west-3': '欧州 (パリ)',
      'eu-south-2': '欧州 (スペイン)',
      'eu-north-1': '欧州 (ストックホルム)',
      'eu-central-2': '欧州 (チューリッヒ)',
      'il-central-1': 'イスラエル (テルアビブ)',
      'mx-central-1': 'メキシコ (中部)',
      'me-south-1': '中東 (バーレーン)',
      'me-central-1': '中東 (アラブ首長国連邦)',
      'sa-east-1': '南米 (サンパウロ)',
      'us-gov-east-1': 'AWS GovCloud (米国東部)',
      inviteTip:
        '招待できるのは登録済みのユーザーのみです。招待を送る前にアカウントを登録してください。',
      secretKey: 'シークレットキー',
      publicKey: '公開鍵',
      secretKeyMessage: 'シークレットキーを入力してください',
      publicKeyMessage: '公開鍵を入力してください',
      hostMessage: 'ホストを入力してください',
      configuration: '設定',
      langfuseDescription:
        'LLMアプリケーションのデバッグと改善のためのトレース、評価、プロンプト管理、メトリクス。',
      viewLangfuseSDocumentation: 'Langfuseのドキュメントを表示',
      view: '表示',
      mcp: 'MCP',

      mineru: {
        modelNameRequired: 'モデル名は必須です',
        apiServerRequired: 'MinerU APIサーバー設定は必須です',
        serverUrlBackendLimit:
          'MinerUサーバーURLアドレスはHTTPクライアントバックエンドでのみ使用できます',
        apiserver: 'MinerU APIサーバー設定',
        outputDir: 'MinerU出力ディレクトリのパス',
        backend: 'MinerU処理バックエンドの種類',
        serverUrl: 'MinerUサーバーURLアドレス',
        deleteOutput: '処理後に出力ファイルを削除',
        selectBackend: '処理バックエンドを選択',

        backendOptions: {
          pipeline: '標準パイプライン処理',
          vlmTransformers: 'Vision Language Model (Transformers使用)',
          vlmVllmEngine: 'Vision Language Model (vLLMエンジン使用)',
          vlmHttpClient: 'Vision Language Model (HTTPクライアント経由)',
          vlmMlxEngine: 'Vision Language Model (MLXエンジン使用)',
          vlmVllmAsyncEngine:
            'Vision Language Model (vLLM非同期エンジン使用、実験的機能)',
          vlmLmdeployEngine:
            'Vision Language Model (LMDeployエンジン使用、実験的機能)',
        },
      },

      somark: {
        modelNameMessage: 'モデル名を入力してください',
        baseUrl: 'ベースURL',
        baseUrlMessage: 'ベースURLを入力してください',
        baseUrlPlaceholder:
          'SoMark APIの場合、中国本土では https://somark.cn/api/v1 を、中国本土以外(台湾、香港、マカオ、海外を含む)では https://somark.ai/api/v1 を使用してください。セルフホスト環境の場合は、ローカルのベースURLを使用してください',
        apiKey: 'APIキー',
        apiKeyPlaceholder:
          'SoMark APIを使用する場合は必須です。セルフホスト環境の場合は空欄のままにしてください',
        verifyPassed: '検証済み',
        verifyFailed: '検証に失敗しました',
        sectionElementFormats: '要素フォーマット',
        imageFormat: '画像フォーマット',
        formulaFormat: '数式フォーマット',
        tableFormat: 'テーブルフォーマット',
        csFormat: '化学構造式フォーマット',
        formatOptions: {
          url: 'URL',
          base64: 'Base64',
          none: 'なし',
          latex: 'LaTeX',
          mathml: 'MathML',
          ascii: 'ASCII',
          html: 'HTML',
          markdown: 'Markdown',
          image: '画像',
        },
        sectionFeatureConfig: '機能設定',
        enableInlineImage: 'インライン画像を有効化',
        enableTableImage: 'テーブル画像を有効化',
        enableImageUnderstanding: '画像理解を有効化',
        enableTitleLevelRecognition: '見出しレベル認識を有効化',
        enableTextCrossPage: 'ページをまたぐテキストの結合を有効化',
        enableTableCrossPage: 'ページをまたぐテーブルの結合を有効化',
        keepHeaderFooter: 'ヘッダー・フッターを保持',
        enablePageRotate: 'ページの向き補正を有効化',
      },

      modelTypes: {
        chat: 'チャット',
        embedding: '埋め込み',
        rerank: '再ランク',
        sequence2text: 'ASR',
        tts: 'TTS',
        image2text: 'VLM',
        ocr: 'OCR',
        speech2text: 'ASR',
        decision: 'Decision',
        scoring: 'スコアリング',
      },

      showToc: 'コンテンツを表示',
      hideToc: 'コンテンツを非表示',
      listModels: 'モデル一覧',
      allModels: 'すべてのモデル',
      listModelsSearchPlaceholder: 'モデルを検索…',
      listModelsEmpty: '利用可能なモデルがありません',
      listModelsLoading: 'モデルを読み込み中…',
      selectModelBeforeVerify:
        '検証する前に、少なくとも1つのモデルを選択してください。',
      selectModelBeforeSave:
        '保存する前に、少なくとも1つのモデルを検出して選択してください。',
      addCustomModel: 'カスタムモデルを追加',
      addCustomModelTitle: 'カスタムモデルを追加',
      batchAddModels: '表示中のモデルをすべて追加',
      batchRemoveModels: '表示中のモデルをすべて削除',
      batchVerifyModels: 'すべてのモデルを検証',
      moreActions: 'その他の操作',
      editCustomModelTitle: 'モデルを編集',
      modelMaxTokens: '最大トークン数',
      modelFeatures: 'モデル機能',
      modelFeatureToolCall: 'ツールコール',
      modelFeatureImageSupport: '画像サポート',
      modelFeatureImageSupportTip:
        'これがオンの場合のみ、Scored Switchは画像を受け付けます。',
      modelFeatureBoxSupport: '画像内検索',
      modelFeatureBoxSupportTip:
        'これがオンの場合のみ、Scored Switchは画像内の位置を質問できます。',
      modelFeatureYesNo: 'はい／いいえの質問',
      modelFeatureYesNoTip:
        'これがオンの場合のみ、Scored Switchははい／いいえの質問をして確率を読み取れます。',
      modelFeatureLevels: '順序付きレベル',
      modelFeatureLevelsTip:
        'これがオンの場合のみ、Scored Switchは順序付きレベルでケースを評価できます。',
      modelFeatureFields: 'フィールド抽出',
      modelFeatureFieldsTip:
        'オンにすると、Scored Switchはブランチを選ぶ代わりに型付きフィールドを送ります。',
      modelFeatureFieldText: 'テキストフィールド',
      modelFeatureFieldTextTip:
        'テキストの範囲を抽出します。値は null になる場合があります。',
      modelFeatureFieldDate: '日付フィールド',
      modelFeatureFieldDateTip: '日付を抽出または計算します。',
      modelFeatureFieldTime: '時刻フィールド',
      modelFeatureFieldTimeTip: '時刻を抽出します。',
      modelFeatureFieldDateTime: '日時フィールド',
      modelFeatureFieldDateTimeTip: '時刻付きの日付を抽出します。',
      modelFeatureFieldDuration: '期間フィールド',
      modelFeatureFieldDurationTip: '時間の長さを抽出します。',
      modelFeatureFieldNumber: '数値フィールド',
      modelFeatureFieldNumberTip: '数値を抽出または計算します。',
      modelFeatureFieldList: 'リストフィールド',
      modelFeatureFieldListTip: 'テキスト、数値、日付のリストを抽出します。',
      modelFeatureFieldEstimate: '推定フィールド',
      modelFeatureFieldEstimateTip: '中央値と低〜高の区間を持つ値を返します。',
      modelFeatureFieldForecast: '予測フィールド',
      modelFeatureFieldForecastTip:
        '将来の各ステップについて推定値を1つ返します。',
      modelFeatureFunctionCall: 'ファンクションコール',
      modelNameRequired: 'モデル名は必須です',
      modelNameDuplicate: 'モデル名はすでに存在します',
      modelTypeRequired: '少なくとも1つのモデルタイプを選択してください',
      modelMaxTokensMessage: '最大トークン数は数値で入力してください',
      modelMaxTokensMinMessage: '最大トークン数は0以上で入力してください',
    },

    message: {
      registered: '登録完了！',
      logout: 'ログアウト',
      logged: 'ログイン完了！',
      pleaseSelectChunk: 'チャンクを選択してください！',
      modified: '変更されました',
      created: '作成されました',
      deleted: '削除されました',
      deleteIncomplete:
        '完全に削除できたことを確認できませんでした。再試行する前に残りのドキュメントを確認してください。',
      noLangfuseConfigToDelete: '削除するLangfuse設定がありません',
      renamed: '名前が変更されました',
      operated: '操作が完了しました',
      compileAutoGenerated:
        'コンパイルはドキュメントの解析時に自動で実行されます。手動でトリガーする必要はありません。',
      compileNotSupported:
        'ここでは手動コンパイルはサポートされていません。ドキュメントの解析時に自動で実行されます。',
      updated: '更新されました',
      uploaded: 'アップロードされました',
      200: 'サーバーはリクエストされたデータを正常に返しました。',
      201: 'データが正常に作成または変更されました。',
      202: 'リクエストがバックグラウンドでキューに入れられました（非同期タスク）。',
      204: 'データが正常に削除されました。',
      400: '発行されたリクエストにエラーがあり、サーバーはデータを作成または変更しませんでした。',
      401: 'ユーザーには権限がありません（トークン、ユーザー名、またはパスワードが間違っています）。',
      403: 'ユーザーは認証されていますが、アクセスは禁止されています。',
      404: 'リクエストされたレコードが存在せず、サーバーは操作を実行しませんでした。',
      406: 'リクエストされた形式は利用できません。',
      410: 'リクエストされたリソースは永久に削除され、再び利用できません。',
      413: '一度にアップロードされたファイルの合計サイズが大きすぎます。',
      422: 'オブジェクトを作成するときに検証エラーが発生しました。',
      500: 'サーバーエラーが発生しました。サーバーを確認してください。',
      502: 'ゲートウェイエラー。',
      503: 'サービスが利用できず、サーバーが一時的に過負荷状態かメンテナンス中です。',
      504: 'ゲートウェイタイムアウト。',
      requestError: 'リクエストエラー',

      networkAnomalyDescription:
        'ネットワークに異常があり、サーバーに接続できません。',

      networkAnomaly: 'ネットワーク異常',
      hint: 'ヒント',
      registerDisabled: 'ユーザー登録は無効になっています',
    },

    fileManager: {
      name: '名前',
      uploadDate: 'アップロード日',
      knowledgeBase: 'ナレッジベース',
      size: 'サイズ',
      action: 'アクション',
      addToKnowledge: 'ナレッジベースにリンク',
      pleaseSelect: '選択してください',
      newFolder: '新しいフォルダ',
      file: 'ファイル',
      uploadFile: 'ファイルをアップロード',
      parseOnCreation: '作成時に解析',
      directory: 'ディレクトリ',
      uploadTitle: 'クリックまたはドラッグしてファイルをアップロード',

      uploadDescription:
        'RAGFlowは、単一またはバッチでのファイルアップロードをサポートします。ローカルにデプロイされた RAGFlow の場合: アップロードごとの合計ファイルサイズ制限は 1GB、バッチアップロードの制限は 32 ファイルです。アカウントごとのファイル総数には制限がありません。cloud.ragflow.io の場合: アップロードごとの合計ファイルサイズ制限は 10MB、各ファイルは 10MB を超えず、アカウントごとに最大 128 ファイルまでです。',

      local: 'ローカルアップロード',
      s3: 'S3アップロード',
      preview: 'プレビュー',
      fileError: 'ファイルエラー',

      uploadLimit:
        'RAGFlowは、単一またはバッチでのファイルアップロードをサポートします。ローカルにデプロイされた RAGFlow の場合: アップロードごとの合計ファイルサイズ制限は 1GB、バッチアップロードの制限は 32 ファイルです。アカウントごとのファイル総数には制限がありません。cloud.ragflow.io の場合: アップロードごとの合計ファイルサイズ制限は 10MB、各ファイルは 10MB を超えず、アカウントごとに最大 128 ファイルまでです。',

      destinationFolder: '保存先フォルダ',
      uploadFolderTitle: 'フォルダをアップロード',
      folder: 'フォルダ',
      files: 'ファイル',
      allFiles: 'すべてのファイル',
      pleaseUploadAtLeastOneFile:
        '少なくとも1つのファイルをアップロードしてください',
    },

    flow: {
      cite: '引用を表示',
      citeTip: '引用に関するヒント',
      name: '名前',
      nameMessage: '名前を入力してください',
      description: '説明',
      examples: '例',
      to: '宛先',
      msg: 'メッセージ',
      messagePlaceholder: 'メッセージを入力',
      messageMsg: 'メッセージを入力するか、このフィールドを削除してください。',
      aggregationIncomplete: 'すべての集約グループと変数を入力してください',
      inputOptionsIncomplete:
        'ドロップダウンの選択肢に空の項目は含められません',
      dataOperationsEntriesIncomplete:
        '実行前にすべてのデータ操作エントリを入力してください',
      invokeVariablesIncomplete:
        '実行前にすべての変数マッピングを入力してください',
      addField: 'フィールドを追加',
      addMessage: 'メッセージを追加',
      loop: 'ループ',

      loopTip:
        'ループは現在のコンポーネントのループ回数の上限です。ループの値を超えると、コンポーネントが現在のタスクを完了できないことを意味します。エージェントを再最適化してください。',

      yes: 'はい',
      no: 'いいえ',
      key: 'キー',
      componentId: 'コンポーネントID',
      add: '追加',
      operation: '操作',
      run: '実行',
      save: '保存',
      saveDraft: '下書きを保存',
      title: 'ID:',
      beginDescription: 'ここからフローが始まります。',
      answerDescription: `人間とボットの間のインターフェースとして機能し、ユーザーの入力を受け取り、エージェントの応答を表示するコンポーネント。`,
      retrievalDescription: `指定されたナレッジベースから情報を取得し、情報が見つからない場合は「空の応答」を返すコンポーネント。正しいナレッジベースが選択されていることを確認してください。`,
      generateDescription: `LLMに応答を生成させるコンポーネント。プロンプトが正しく設定されていることを確認してください。`,
      categorizeDescription: `LLMを使用してユーザーの入力を事前定義されたカテゴリに分類するコンポーネント。各カテゴリの名前、説明、例、および対応する次のコンポーネントを指定してください。`,
      scoredSwitchDescription:
        'モデルによるスイッチ。選択したスコアリングモデルがすべての選択肢をスコアリングし、最も高いスコアが勝ちます。任意のエスカレーションでは、スコアが接近しすぎている場合や低すぎる場合に、下流のLLMノードへケースを引き渡します。',
      scoredSwitchModel: 'スコアリングモデル',
      scoredSwitchModelTip:
        'スコアリングタイプで追加されたモデルだけが表示されます。チャットモデルは選択できません。',
      scoredSwitchEscalateToLlm: 'LLMへエスカレーション',
      scoredSwitchEscalateToLlmTip:
        'オンの場合、差が小さい、トップスコアが低い、または完全に同点のときにエスカレーションハンドルが使われます。そのハンドルをLLMノードに接続してください。オフの場合は常に最も高いスコアが勝ち、同点では最も早い選択肢が残り、エスカレーションハンドルは非表示になります。',
      scoredSwitchMarginThreshold: 'スコア差',
      scoredSwitchMarginThresholdTip:
        'トップスコアから2番目のスコアを引いた値がこれより小さい場合にエスカレーションします。0.15 は差が0.15未満だと接近しすぎという意味です。デフォルトは0.15。エスカレーションがオンの場合、完全な同点は常にエスカレーションします。',
      scoredSwitchMinTopScore: '勝者の最小スコア',
      scoredSwitchMinTopScoreTip:
        'トップスコアがこれを下回る場合にエスカレーションします。0でこのチェックはオフになります。デフォルトは0。',
      scoredSwitchRequestFormat: '画像の送信方法',
      scoredSwitchRequestFormatTip:
        '「メッセージ内」ではケースのテキストと一緒に各画像を送ります。「別ファイル」では画像を個別に送ります。スコアリングモデルによっては後者が必要な場合があります。',
      scoredSwitchContentParts: 'メッセージ内',
      scoredSwitchAssets: '別ファイルとして',
      scoredSwitchOutputChosenId:
        '勝った選択肢のID。ケースがエスカレーションした場合は空です。',
      scoredSwitchOutputChosenLabel:
        '勝った選択肢のラベル。ケースがエスカレーションした場合は空です。',
      scoredSwitchOutputScores:
        'キーが選択肢のラベル、値が0から1の確率であるオブジェクト。例：{"Approve": 0.82, "Reject": 0.18}',
      scoredSwitchOutputMargin: 'トップスコアから2番目のスコアを引いた値。',
      scoredSwitchOutputEscalated:
        'ケースがエスカレーションハンドル経由で送られた場合に true。',
      scoredSwitchOutputSelectedHandle: '実行された出力ハンドルのID。',
      scoredSwitchOutputConfidence: 'モデルが返す場合の信頼度。',
      scoredSwitchOutputRaw: '切り詰められたモデルの応答。',
      scoredSwitchYesNo: 'はい／いいえの質問',
      scoredSwitchYesNoTip:
        'モデルは答えが「はい」である確率を0から1で返します。ブランチは追加されません。',
      scoredSwitchLevels: '順序付きレベル',
      scoredSwitchLevelsTip:
        'モデルはレベルの中の位置を返します。2つのレベルの間になることもあります。ブランチは追加されません。',
      scoredSwitchBox: '画像内検索',
      scoredSwitchBoxTip:
        '1つのターゲットの4辺を、それぞれ0から1の割合で返します。ブランチは追加されません。',
      scoredSwitchAddQuestion: '質問を追加',
      scoredSwitchQuestionInstructions: '質問',
      scoredSwitchLevelName: 'レベル名',
      scoredSwitchAddLevel: 'レベルを追加',
      scoredSwitchTrueMeans: '「はい」の意味',
      scoredSwitchFalseMeans: '「いいえ」の意味',
      scoredSwitchOutputAnswers:
        '質問名またはフィールド名をキーとする回答。選択ブランチはルートの選択によってのみ駆動されます。はい／いいえの回答は0から1の確率です。順序付きレベルの回答はレベル上の位置です。ボックスは {top, bottom, left, right} で、各値は0から1です。テキスト、日付、時刻、日時、期間、数値の回答には value、guess、span、p_null、confidence が含まれます。入力から判断できない場合、value は null です。リストの回答には value と spans が含まれます。推定には value、mean、median、p10、p90、p_below、p_above が含まれます。予測はステップごとに推定を1つ追加します。',
      scoredSwitchOutputUsage:
        'モデルが報告する場合の state_tokens、image_tokens、schema_tokens、input_tokens、output_tokens、passes。',
      scoredSwitchOutputStateText:
        'リクエストされた場合に、文字スパンが参照するテキスト。',
      scoredSwitchImage: '画像',
      scoredSwitchImageTip:
        '任意の画像変数。PNG、JPEG、WebP のバイトがケースと一緒に送られます。テキストのみを送る場合は空欄にしてください。',
      scoredSwitchInstructions: '指示',
      scoredSwitchInstructionsTip:
        '選択肢と一緒に送られる質問。空欄の場合はデフォルトの選択質問を使用します。',
      scoredSwitchAddOption: '選択肢を追加',
      scoredSwitchEscalate: 'エスカレーション',
      scoredSwitchOptionMinimum: '選択肢を2つ以上追加してください',
      scoredSwitchQuestionRequired: '追加の質問には説明が必要です',
      scoredSwitchLevelMinimum: '少なくとも2つのレベルを追加してください',
      scoredSwitchFieldMinimum: 'フィールドを1つ以上追加してください',
      scoredSwitchFieldName: 'フィールド名',
      scoredSwitchFieldNameInvalid:
        'フィールド名は文字またはアンダースコアで始める必要があります',
      scoredSwitchListItemsRequired: 'リストには項目の種類が必要です',
      scoredSwitchEstimateBoundsRequired: '推定には最小値と最大値が必要です',
      scoredSwitchForecastRequired: '予測には期間と間隔が必要です',
      scoredSwitchDecimalsRange: '小数点以下の桁数は0から6です',
      scoredSwitchFieldText: 'テキスト',
      scoredSwitchFieldDate: '日付',
      scoredSwitchFieldTime: '時刻',
      scoredSwitchFieldDateTime: '日時',
      scoredSwitchFieldDuration: '期間',
      scoredSwitchFieldNumber: '数値',
      scoredSwitchFieldList: 'リスト',
      scoredSwitchFieldEstimate: '推定',
      scoredSwitchFieldForecast: '予測',
      scoredSwitchFieldUnit: '単位',
      scoredSwitchFieldDecimals: '小数桁数',
      scoredSwitchFieldInteger: '整数',
      scoredSwitchFieldMin: '最小値',
      scoredSwitchFieldMax: '最大値',
      scoredSwitchFieldStep: 'ステップ',
      scoredSwitchFieldHorizon: '先のステップ数',
      scoredSwitchScaleLinear: '線形',
      scoredSwitchScaleLog: '対数',
      scoredSwitchReferenceDate: '基準日',
      scoredSwitchReferenceDateTip:
        '年が書かれていない日付の基準となる任意のISO日付。',
      scoredSwitchQuantiles: '分位点を含める',
      scoredSwitchQuantilesTip: '推定に99個のパーセンタイルを追加します。',
      scoredSwitchStateText: 'ソーステキストを返す',
      scoredSwitchStateTextTip: '文字スパンが参照するテキストを返します。',
      scoredSwitchFieldImageTip:
        '埋め込み画像は最大4枚（PNG、JPEG、WebP）。リモートアドレスは使えません。テキストのみを送る場合は空欄にしてください。',
      scoredSwitchUnit_seconds: '秒',
      scoredSwitchUnit_minutes: '分',
      scoredSwitchUnit_hours: '時間',
      scoredSwitchUnit_days: '日',
      scoredSwitchUnit_weeks: '週',
      scoredSwitchUnit_months: '月',
      scoredSwitchUnit_years: '年',
      scoredSwitchInterval_step: 'ステップ',
      scoredSwitchInterval_minute: '分',
      scoredSwitchInterval_hour: '時間',
      scoredSwitchInterval_day: '日',
      scoredSwitchInterval_week: '週',
      scoredSwitchInterval_month: '月',
      scoredSwitchInterval_quarter: '四半期',
      scoredSwitchInterval_year: '年',
      relevantDescription: `LLMを使用して、上流の出力がユーザーの最新のクエリに関連しているかどうかを評価するコンポーネント。各判定結果に対して次のコンポーネントを指定してください。`,
      rewriteQuestionDescription: `ナレッジベースから関連情報を取得できなかった場合にユーザーのクエリを修正するコンポーネント。定義されたループの上限に達するまでこのプロセスを繰り返します。上流が「Relevant」、下流が「Retrieval」であることを確認してください。`,

      messageDescription:
        '静的メッセージを送信するコンポーネント。複数のメッセージが提供されている場合は、その中からランダムに1つを選択して送信します。下流がインターフェースコンポーネント「Answer」であることを確認してください。',

      keywordDescription: `ユーザーの入力からトップNの検索結果を取得するコンポーネント。使用前にTopNの値が適切に設定されていることを確認してください。`,
      switchDescription: `前のコンポーネントの出力に基づいて条件を評価し、それに応じて実行の流れを指示するコンポーネント。ケースを定義し、各ケースのアクションまたは条件が満たされない場合のデフォルトアクションを指定することで、複雑な分岐ロジックを可能にします。`,
      wikipediaDescription: `wikipedia.orgから検索を行うコンポーネントで、TopNを使用して検索結果の数を指定します。既存のナレッジベースを補完します。`,

      promptText: `以下の段落を要約してください。数字に注意し、事実を捏造しないでください。段落は次の通りです：
        {input}
  上記は要約する必要がある内容です。`,

      createGraph: 'エージェントを作成',
      createFromTemplates: 'テンプレートから作成',
      retrieval: '検索',
      generate: '生成',
      answer: 'インタラクション',
      categorize: '分類',
      scoredSwitch: 'Scored Switch',
      relevant: '関連性',
      rewriteQuestion: '質問を再生成',
      rewrite: '再生成',
      begin: '開始',
      message: 'メッセージ',
      blank: '空白',
      createFromNothing: '最初からエージェントを作成',
      addItem: '項目を追加',
      addSubItem: 'サブ項目を追加',
      nameRequiredMsg: '名前は必須です',
      nameRepeatedMsg: '名前が重複しています',
      keywordExtract: 'キーワード抽出',
      keywordExtractDescription: `ユーザーのクエリからキーワードを抽出するコンポーネントで、Top Nは抽出するキーワードの数を指定します。`,
      baidu: 'Baidu',
      baiduDescription: `baidu.comから検索を行うコンポーネントで、TopNを使用して検索結果の数を指定します。既存のナレッジベースを補完します。`,
      duckDuckGo: 'DuckDuckGo',

      duckDuckGoDescription:
        'duckduckgo.comから検索を行うコンポーネントで、TopNを使用して検索結果の数を指定します。既存のナレッジベースを補完します。',

      searXNG: 'SearXNG',

      searXNGDescription:
        'SearXNGのインスタンスURLを提供して検索を行うコンポーネント。TopNとインスタンスURLを指定してください。',

      docGenerator: 'ドキュメント生成',
      docGeneratorDescription: `Markdown コンテンツからファイルを生成します。`,
      subtitle: 'サブタイトル',
      logoImage: 'ロゴ画像',
      logoPosition: 'ロゴ位置',
      logoWidth: 'ロゴ幅',
      logoHeight: 'ロゴ高さ',
      fontFamily: 'フォントファミリー',
      fontSize: 'フォントサイズ',
      titleFontSize: 'タイトルフォントサイズ',
      pageSize: 'ページサイズ',
      orientation: '向き',
      marginTop: '上余白',
      marginBottom: '下余白',
      filename: 'ファイル名',
      outputDirectory: '出力ディレクトリ',
      addPageNumbers: 'ページ番号を追加',
      addTimestamp: 'タイムスタンプを追加',
      watermarkText: '透かしテキスト',
      headerText: 'ヘッダーテキスト',
      footerText: 'フッターテキスト',
      contentPlaceholder: 'Markdownコンテンツを入力...',
      filenamePlaceholder: 'document.ext（空欄の場合は自動生成）',
      contentRequired: 'コンテンツは必須です',
      fontSizeMin: 'フォントサイズは12以上でなければなりません',

      messageHistoryWindowSizeTip:
        'LLMに表示される会話履歴のウィンドウサイズ。大きいほど良いですが、LLMの最大トークン制限に注意してください。',

      wikipedia: 'Wikipedia',
      pubMed: 'PubMed',

      pubMedDescription:
        'https://pubmed.ncbi.nlm.nih.gov/から検索を行うコンポーネントで、TopNを使用して検索結果の数を指定します。既存のナレッジベースを補完します。',

      email: 'メールアドレス',

      emailTip:
        'メールアドレスは必須項目です。ここにメールアドレスを入力してください。',

      arXiv: 'ArXiv',

      arXivDescription:
        'https://arxiv.org/から検索を行うコンポーネントで、TopNを使用して検索結果の数を指定します。既存のナレッジベースを補完します。',

      sortBy: '並び替え',
      submittedDate: '提出日',
      lastUpdatedDate: '最終更新日',
      relevance: '関連性',
      google: 'Google',

      googleDescription:
        'https://www.google.com/から検索を行うコンポーネントで、TopNを使用して検索結果の数を指定します。既存のナレッジベースを補完します。これにはserpapi.comからのAPIキーが必要です。',

      bing: 'Bing',

      bingDescription:
        'https://www.bing.com/から検索を行うコンポーネントで、TopNを使用して検索結果の数を指定します。既存のナレッジベースを補完します。これにはmicrosoft.comからのAPIキーが必要です。',

      apiKey: 'APIキー',
      country: '国と地域',
      language: '言語',
      googleScholar: 'Google Scholar',

      googleScholarDescription:
        'このコンポーネントは、https://scholar.google.com/ から検索結果を取得するために使用されます。通常、ナレッジベースを補完する役割を果たします。Top Nは、調整する必要がある検索結果の数を指定します。',

      yearLow: '最小年',
      yearHigh: '最大年',
      patents: '特許',
      data: 'データ',
      deepL: 'DeepL',

      deepLDescription:
        'このコンポーネントは、https://www.deepl.com/ から翻訳を取得するために使用されます。通常、より専門的な翻訳結果を提供します。',

      authKey: '認証キー',
      sourceLang: 'ソース言語',
      targetLang: 'ターゲット言語',
      gitHub: 'GitHub',

      githubDescription:
        'このコンポーネントは、https://github.com/ からリポジトリを検索するために使用されます。Top Nは、調整する検索結果の数を指定します。',

      baiduFanyi: 'BaiduFanyi',

      baiduFanyiDescription:
        'このコンポーネントは、https://fanyi.baidu.com/ から翻訳を取得するために使用されます。通常、より専門的な翻訳結果を提供します。',

      appid: 'アプリID',
      secretKey: 'シークレットキー',
      domain: 'ドメイン',
      transType: '翻訳タイプ',

      baiduSecretKeyOptions: {
        translate: '一般翻訳',
        fieldtranslate: '専門分野翻訳',
      },

      baiduDomainOptions: {
        it: '情報技術',
        finance: '金融と経済',
        machinery: '機械製造',
        senimed: '生物医学',
        novel: 'オンライン文学',
        academic: '学術論文',
        aerospace: '航空宇宙',
        wiki: '人文社会科学',
        news: 'ニュースと情報',
        law: '法律と規制',
        contract: '契約',
      },

      baiduSourceLangOptions: {
        auto: '自動検出',
        zh: '中国語',
        en: '英語',
        yue: '広東語',
        wyw: '古典中国語',
        jp: '日本語',
        kor: '韓国語',
        fra: 'フランス語',
        spa: 'スペイン語',
        th: 'タイ語',
        ara: 'アラビア語',
        ru: 'ロシア語',
        pt: 'ポルトガル語',
        de: 'ドイツ語',
        it: 'イタリア語',
        el: 'ギリシャ語',
        nl: 'オランダ語',
        pl: 'ポーランド語',
        bul: 'ブルガリア語',
        est: 'エストニア語',
        dan: 'デンマーク語',
        fin: 'フィンランド語',
        cs: 'チェコ語',
        rom: 'ルーマニア語',
        slo: 'スロベニア語',
        swe: 'スウェーデン語',
        hu: 'ハンガリー語',
        cht: '繁体字中国語',
        vie: 'ベトナム語',
      },

      qWeather: 'QWeather',

      qWeatherDescription:
        'このコンポーネントは、https://www.qweather.com/ から天気関連の情報を取得するために使用されます。天気、指数、空気質を取得できます。',

      lang: '言語',
      type: 'タイプ',
      webApiKey: 'Web APIキー',
      userType: 'ユーザータイプ',
      timePeriod: '期間',

      qWeatherLangOptions: {
        zh: '簡体字中国語',
        'zh-hant': '繁体字中国語',
        en: '英語',
        de: 'ドイツ語',
        es: 'スペイン語',
        fr: 'フランス語',
        it: 'イタリア語',
        ja: '日本語',
        ko: '韓国語',
        ru: 'ロシア語',
        hi: 'ヒンディー語',
        th: 'タイ語',
        ar: 'アラビア語',
        pt: 'ポルトガル語',
        bn: 'ベンガル語',
        ms: 'マレー語',
        nl: 'オランダ語',
        el: 'ギリシャ語',
        la: 'ラテン語',
        sv: 'スウェーデン語',
        id: 'インドネシア語',
        pl: 'ポーランド語',
        tr: 'トルコ語',
        cs: 'チェコ語',
        et: 'エストニア語',
        vi: 'ベトナム語',
        fil: 'フィリピン語',
        fi: 'フィンランド語',
        he: 'ヘブライ語',
        is: 'アイスランド語',
        nb: 'ノルウェー語',
      },

      qWeatherTypeOptions: {
        weather: '天気予報',
        indices: '天気生活指数',
        airquality: '空気質',
      },

      qWeatherUserTypeOptions: {
        free: '無料会員',
        paid: '有料会員',
      },

      qWeatherTimePeriodOptions: {
        now: '現在',
        '3d': '3日間',
        '7d': '7日間',
        '10d': '10日間',
        '15d': '15日間',
        '30d': '30日間',
      },

      publish: 'API',
      exeSQL: 'ExeSQL',

      exeSQLDescription:
        'このコンポーネントは、SQL文を介して対応するリレーショナルデータベースから結果をクエリします。MySQL、PostgreSQL、MariaDBをサポートします。',

      dbType: 'データベースタイプ',
      database: 'データベース',
      username: 'ユーザー名',
      host: 'ホスト',
      port: 'ポート',
      password: 'パスワード',
      switch: 'スイッチ',
      logicalOperator: '論理演算子',

      switchOperatorOptions: {
        equal: '等しい',
        notEqual: '等しくない',
        gt: 'より大きい',
        ge: '以上',
        lt: 'より小さい',
        le: '以下',
        contains: '含む',
        notContains: '含まない',
        startWith: 'で始まる',
        endWith: 'で終わる',
        empty: '空',
        notEmpty: '空でない',
        in: '含む',
        notIn: '含まない',
        is: '等しい',
        isNot: '等しくない',
      },

      switchLogicOperatorOptions: {
        and: 'かつ',
        or: 'または',
      },

      operator: '演算子',
      value: '値',
      useTemplate: 'このテンプレートを使用',
      wenCai: 'WenCai',
      queryType: 'クエリタイプ',

      wenCaiDescription:
        'このコンポーネントは、株式、ファンドなど、幅広い金融分野の情報を取得するために使用できます。',

      wenCaiQueryTypeOptions: {
        stock: '株式',
        zhishu: '指数',
        fund: 'ファンド',
        hkstock: '香港株',
        usstock: '米国株式市場',
        threeboard: '新OTC市場',
        conbond: '転換社債',
        insurance: '保険',
        futures: '先物',
        lccp: 'ファイナンス',
        foreign_exchange: '外国通貨',
      },

      akShare: 'AkShare',

      akShareDescription:
        'このコンポーネントは、Eastmoneyウェブサイトから対応する株式のニュース情報を取得するために使用できます。',

      yahooFinance: 'YahooFinance',

      yahooFinanceDescription:
        'このコンポーネントは、提供されたティッカーシンボルに基づいて会社情報をクエリします。',

      crawler: 'Webクローラー',

      crawlerDescription:
        'このコンポーネントは、指定されたURLからHTMLソースコードをクロールするために使用できます。',

      proxy: 'プロキシ',

      crawlerResultOptions: {
        html: 'HTML',
        markdown: 'Markdown',
        content: 'コンテンツ',
      },

      extractType: '抽出タイプ',
      info: '情報',
      history: '履歴',
      financials: '財務',
      balanceSheet: '貸借対照表',
      cashFlowStatement: 'キャッシュフロー計算書',
      jin10: 'Jin10',

      jin10Description:
        'このコンポーネントは、Jin10オープンプラットフォームから金融セクターの情報にアクセスするために使用できます。クイックニュース、カレンダー、相場、参考情報などを含みます。',

      flashType: 'フラッシュタイプ',
      filter: 'フィルター',
      contain: '含む',
      calendarType: 'カレンダータイプ',
      calendarDatashape: 'カレンダーデータ形状',
      symbolsDatatype: 'シンボルデータタイプ',
      symbolsType: 'シンボルタイプ',

      jin10TypeOptions: {
        flash: 'クイックニュース',
        calendar: 'カレンダー',
        symbols: '相場',
        news: '参考情報',
      },

      jin10FlashTypeOptions: {
        '1': '市場ニュース',
        '2': '先物ニュース',
        '3': '米国・香港ニュース',
        '4': 'A株ニュース',
        '5': '商品・外国為替ニュース',
      },

      jin10CalendarTypeOptions: {
        cj: 'マクロ経済データカレンダー',
        qh: '先物カレンダー',
        hk: '香港株式市場カレンダー',
        us: '米国株式市場カレンダー',
      },

      jin10CalendarDatashapeOptions: {
        data: 'データ',
        event: 'イベント',
        holiday: '休日',
      },

      jin10SymbolsTypeOptions: {
        GOODS: '商品相場',
        FOREX: '外国為替相場',
        FUTURE: '国際市場相場',
        CRYPTO: '暗号通貨相場',
      },

      jin10SymbolsDatatypeOptions: {
        symbols: '商品リスト',
        quotes: '最新市場相場',
      },

      concentrator: 'コンセントレーター',

      concentratorDescription:
        '上流コンポーネントからの出力を受け取り、それを下流コンポーネントへの入力として渡すコンポーネント。',

      tuShare: 'TuShare',

      tuShareDescription:
        'このコンポーネントは、主流の金融ウェブサイトから金融ニュースの概要を取得し、業界および定量的研究を支援するために使用できます。',

      tuShareSrcOptions: {
        sina: '新浪',
        wallstreetcn: '華爾街見聞',
        '10jqka': '同花順',
        eastmoney: '東方財富',
        yuncaijing: '雲財經',
        fenghuang: '鳳凰網',
        jinrongjie: '金融界',
      },

      token: 'トークン',
      src: 'ソース',
      startDate: '開始日',
      endDate: '終了日',
      keyword: 'キーワード',
      note: 'メモ',
      noteDescription: 'メモ',
      notePlaceholder: 'メモを入力してください',
      invoke: '呼び出し',

      invokeDescription:
        'このコンポーネントはリモートエンドポイント呼び出しを行うことができます。他のコンポーネントの出力をパラメータとして使用するか、定数パラメータを設定してリモート関数を呼び出します。',

      url: 'URL',
      method: 'メソッド',
      timeout: 'タイムアウト',
      headers: 'ヘッダー',
      cleanHtml: 'HTMLをクリーン',

      cleanHtmlTip:
        '応答がHTML形式であり、主要なコンテンツのみが必要な場合は、これをオンにしてください。',

      invalidUrl:
        '有効なURLまたは{variable_name}または{component@variable}形式の変数プレースホルダーを含むURLである必要があります',

      reference: '参照',
      input: '入力',
      output: '出力',
      parameter: 'パラメータ',
      howUseId: 'エージェントIDの使用方法',
      content: 'コンテンツ',
      operationResults: '操作結果',
      autosaved: '自動保存済み',
      optional: 'オプション',
      pasteFileLink: 'ファイルリンクを貼り付け',
      testRun: 'テスト実行',
      captureModelInputs: 'モデルの入力をキャプチャ',
      captureModelInputsHint:
        'テスト実行ではエージェントとそのツールが実行されます。キャプチャされた入力を展開したりコピーしたりしても、再実行はされません。',
      modelInputs: 'モデルの入力',
      modelInputSummary:
        '記録されたエントリ：{{count}}件 · 省略された呼び出し：{{omittedCount}}件',
      noModelInputs: 'この実行ではモデル呼び出しはキャプチャされませんでした。',
      modelInputsUnavailable: 'この実行ではモデルの入力を利用できません。',
      testRunError: 'テスト実行に失敗しました（{{code}}）：{{message}}',
      template: 'テンプレート',

      templateDescription:
        'このコンポーネントは、さまざまなコンポーネントの出力を組版するために使用されます。1. Jinja2テンプレートをサポートし、最初に入力をオブジェクトに変換してからテンプレートをレンダリングします。2. {parameter}文字列置換を使用する元の方法も同時に保持します',

      emailComponent: 'メール',
      emailDescription: '指定されたアドレスにメールを送信',
      smtpServer: 'SMTPホスト',
      smtpPort: 'SMTPポート',
      senderEmail: '差出人メールアドレス（From）',
      smtpUsername: 'SMTPログインユーザー名',
      authCode: 'SMTPパスワード/アプリパスワード',
      senderName: '差出人表示名',
      toEmail: '受信者のメール',
      ccEmail: 'CCメール',
      emailSubject: '件名',
      emailContent: '内容',
      smtpServerRequired: 'SMTPサーバーアドレスを入力してください',
      senderEmailRequired: '送信者のメールを入力してください',
      authCodeRequired: '認証コードを入力してください',
      toEmailRequired: '受信者のメールを入力してください',
      emailContentRequired: 'メール内容を入力してください',
      emailSentSuccess: 'メールが正常に送信されました',
      emailSentFailed: 'メールの送信に失敗しました',
      dynamicParameters: '動的パラメータ',

      jsonFormatTip:
        '上流コンポーネントは、次の形式のJSON文字列を提供する必要があります：',

      toEmailTip: 'to_email: 受信者のメール（必須）',
      ccEmailTip: 'cc_email: CCメール',
      subjectTip: 'subject: メールの件名',
      contentTip: 'content: メールの内容',
      jsonUploadTypeErrorMessage: 'jsonファイルをアップロードしてください',
      jsonUploadContentErrorMessage: 'jsonファイルエラー',
      jsonUploadCategoryMismatch:
        'JSONファイルの種類が現在のタブと一致しません。対応するタブに切り替えてから再度インポートしてください。',
      nameExists: '名前は既に存在します',
      prompt: 'プロンプト',

      promptTip:
        'LLMのタスクを説明し、どのように応答すべきかを指定し、他のさまざまな要件を概説するためにシステムプロンプトを使用します。システムプロンプトは、LLMのさまざまなデータ入力として機能するキー（変数）と共に使用されることがよくあります。使用するキーを表示するには、スラッシュ `/` または (x) ボタンを使用します。',

      promptMessage: 'プロンプトは必須です',
      runningHintText: '動作中です...🕞 ',
      exportCurrentPage: '現在のページをエクスポート',
      tags: 'タグ',
      agentCategory: 'キャンバスカテゴリ',
      created: '作成日',
      id: 'ID',
      logTitle: 'タイトル',
      conversationDetail: '会話の詳細',
      user: 'ユーザー',
      assistant: 'アシスタント',

      editTags: 'タグを編集',
      editTagsDescription:
        'タグを追加してエージェントを整理・絞り込みできます。Enterキーまたはカンマで追加します。',
      tagsPlaceholder: 'タグを入力してEnterを押してください',
      tagSuggestionsLabel: '既存のタグ',
      removeTagAriaLabel: '{{tag}}を削除',
      includeHeadingContent: '親見出しの内容を分離',
      includeHeadingContentTip:
        '有効にすると、チャンクには見出しパスとその内容のみが含まれます。親見出しの直後にある内容は、別のチャンクとして保持されます。',
      chunkTokenCap: 'チャンクのトークン上限',
      chunkTokenCapTip:
        'テキストチャンクあたりの最大トークン数。上限を超えたチャンクは文の境界で再分割され、境界のない箇所は強制的に分割されます。表と画像は分割されません。',
      rootAsHeading: '最初のチャンクをグローバルコンテキストとして設定',
      rootAsHeadingTip:
        '最初の分割をグローバルな見出しとして扱い、文書階層全体で一貫したコンテキストを維持します。最初のセクションで対象者を特定する履歴書などに最適です。',
      hierarchyTip:
        '見出しツリーを構築し、各チャンクが完全な祖先パス(例: 第1部 › 第3章 › 第2節 + 本文)を保持する自己完結型のチャンクを生成します。\n\n最適な用途: 法令、規則、契約書、技術仕様書など、各チャンクが階層内の位置によって識別されるべき、高度に構造化されたテキスト。',
      groupTip:
        '選択した見出しレベルで文書をフラットに分割し、隣接する小さなセクションをマージして意味的なつながりを確保します。チャンクには祖先パスは含まれません。\n\n最適な用途: 書籍、マニュアル、レポート、記事など、隣接する段落をまとめて保持することで文章の一貫性が保たれる、流れるような文脈でつながった内容の文書。',
      enableMultiColumn: '多段組みレイアウトを検出',
      enableMultiColumnTip:
        '多段組みのページレイアウトを検出・解析し、正しい読み順を保持します。2段組みや新聞のようなレイアウトのPDFや文書ではこれを有効にしてください。',
      removeToc: '元の目次を削除',
      removeTocTip:
        '元のPDFに含まれる目次を削除し、通常のコンテンツとして解析されたり検索用にチャンク化されたりしないようにします。',
      removeHeaderFooter: 'ヘッダーとフッターを削除',
      autoPlay: '音声を自動再生',
      downloadFileTypeTip: 'ダウンロードするファイルタイプ',
      downloadFileType: 'ダウンロードファイルタイプ',
      formatTypeError: '形式または型のエラー',
      variableNameMessage:
        '変数名には英字、アンダースコア、数字のみ使用できます',
      variableDescription: '変数の説明',
      defaultValue: 'デフォルト値',
      conversationVariable: '会話変数',
      recommended: '推奨',
      customerSupport: 'カスタマーサポート',
      marketing: 'マーケティング',
      visualInputFile: '視覚入力ファイル',
      consumerApp: 'コンシューマーアプリ',
      other: 'その他',
      ingestionPipeline: '取り込みパイプライン',
      agents: 'エージェント',
      publishedAt: '公開日時',
      days: '日',
      beginInput: '開始入力',
      ref: '変数',
      stockCode: '銘柄コード',
      apiKeyPlaceholder:
        'YOUR_API_KEY(https://serpapi.com/manage-api-key から取得)',
      flowStart: '開始',
      flowNum: 'N',
      test: 'テスト',
      extractDepth: '抽出深度',
      format: '形式',
      basic: '基本',
      advanced: '高度',
      general: '一般',
      searchDepth: '検索深度',
      tavilyTopic: 'Tavilyのトピック',
      maxResults: '最大結果数',
      includeAnswer: '回答を含める',
      includeRawContent: '生コンテンツを含める',
      includeImages: '画像を含める',
      includeImageDescriptions: '画像の説明を含める',
      includeDomains: '含めるドメイン',
      ExcludeDomains: '除外するドメイン',
      queritCount: '結果数',
      queritCountTip: '返す検索結果の最大数を設定します。',
      queritChunksPerDoc: 'ドキュメントあたりのチャンク数',
      queritChunksPerDocTip:
        '結果ごとに返す関連テキストチャンクの数を1から3で設定します。',
      queritSiteInclude: '対象サイト',
      queritSiteIncludeTip:
        '指定したドメインまたはWebサイトからの結果のみを返します。',
      queritSiteExclude: '除外サイト',
      queritSiteExcludeTip:
        '指定したドメインまたはWebサイトからの結果を除外します。',
      queritTimeRange: '期間',
      queritTimeRangeTip:
        'd7、w2、m1、y1 のような相対指定、または 2026-01-01to2026-01-31 のような絶対範囲で指定します。',
      queritCountryInclude: '対象の国',
      queritCountryIncludeTip: '指定した国に関連する結果を返します。',
      queritLanguageInclude: '対象の言語',
      queritLanguageIncludeTip: '指定した言語の結果を返します。',
      queritListPlaceholder: '値を入力',
      queritContentsUrls: 'URL',
      queritContentsUrlsTip:
        '絶対URL（HTTPまたはHTTPS）をカンマ区切りで1〜10件入力してください。',
      queritContentsTimeout: 'クロールタイムアウト',
      queritContentsTimeoutTip:
        'ページごとのクロールタイムアウトを1〜60秒で設定します。',
      queritContentsMetadata: 'ページのメタデータを含める',
      queritContentsMetadataTip:
        '可能な場合はページタイトル、公開日時、サイト名、サイトアイコンを返します。',
      Days: '日',
      comma: 'カンマ',
      semicolon: 'セミコロン',
      period: 'ピリオド',
      linebreak: '改行',
      lineBreak: '改行',
      tab: 'タブ',
      space: 'スペース',
      delimiters: '区切り文字',
      delimitersTip:
        '1行に1つの区切り文字。複数文字の区切りもそのまま入力できます（例：##）。バッククォート付き（例：`##`）の場合はハード分割となり、各区切りが新しいチャンクの開始点になり、トークンサイズによるマージは行われません。バッククォートなしの場合はソフト分割となり、区切りは分割点になるだけで、チャンクのトークンサイズまではマージされるため、短いドキュメントでは見た目の変化がないことがあります。',
      childrenDelimitersTip:
        '子分割：各親チャンクはこれらの区切りでさらに子チャンクに分割され、検索に使われます。チャンクのトークンサイズは適用されません。',
      one: '単一',
      oneChunkTitle: '注記',
      oneChunkDescription:
        '解析されたすべてのセクションが順番に1つのチャンクにマージされます。',
      enableVisionEnhancement: 'ビジョン拡張を有効にする',
      enableVisionEnhancementTip:
        '画像と表のブロックの解析にビジョンモデルを使います。オフの場合はプレーンテキストとして扱われます。',
      descriptionLanguage: '説明の言語',
      descriptionLanguageTip:
        'モデルが生成する画像と表の説明に使う言語。空欄の場合はナレッジベースの言語に従います。トークン化と検索には引き続きナレッジベースの言語が使われます。',
      followKnowledgeBaseLanguage: 'ナレッジベースに従う',
      imageOcr: 'OCR',
      imageOcrTip:
        '画像からテキストを抽出します。DeepDocは画像を1ページのドキュメントとして解析するため、レイアウト解析と表構造の認識が含まれます。外部OCRモデルはテキストのみを返します。ビジョン拡張はこのスイッチとは独立して説明を追加します。',
      imageOcrParsingMethod: 'OCRモデル',
      imageOcrParsingMethodTip:
        '設定済みのOCRモデルインスタンスを選択します。DeepDocはローカルで動作し、レイアウト解析と表構造を含みます。外部OCRモデルはテキストのみを返します。',
      imageOcrBuiltInEngine: 'DeepDoc（組み込み）',
      imageOcrModelPlaceholder: 'OCRモデルを選択',
      imageOcrModelsError:
        'OCRモデルを読み込めませんでした。選択は変更されていません。しばらくしてから再試行してください。',
      imageOcrNoModels:
        '利用可能なOCRモデルが追加されていません。モデル設定で追加するか、OCRをオフにしてビジョン拡張を有効にしてください。',
      imageTextSourceRequired:
        '画像にはテキストソースが必要です。OCRまたはビジョン拡張をオンのままにしてください。',
      visionEnhancementPromptTip:
        'ビジョンモデルへのカスタム指示。空欄の場合は組み込みプロンプトを使用します。',
      enableChildrenDelimiters: '子チャンクを検索に使用する',
      merge: 'マージ',
      split: '分割',
      script: 'スクリプト',
      iterationItemDescription:
        '反復処理における現在の要素を表し、後続のステップで参照・操作できます。',
      maxConcurrency: '最大同時実行数',
      maxConcurrencyTip:
        '0または1の場合はアイテムを1つずつ実行します。2以上の場合はその数だけ同時に実行します。',
      guidingQuestion: '誘導質問',
      onFailure: '失敗時',
      userPromptDefaultValue:
        'これはエージェントに送信する必要がある指示です。',
      search: '検索',
      communication: 'コミュニケーション',
      developer: '開発者',
      typeCommandORsearch: 'コマンドを入力または検索...',
      builtIn: '組み込み',
      ExceptionDefaultValue: '例外時のデフォルト値',
      exceptionMethod: '例外処理方法',
      maxRounds: '最大リフレクション回数',
      delayAfterError: 'エラー後の遅延',
      maxRetries: '最大リトライ回数',
      toolTimeout: 'ツールタイムアウト',
      toolTimeoutTip:
        '1回のツール呼び出しのタイムアウト（秒）。MCPツールも含みます。長時間かかるツールでは値を大きくしてください。',
      advancedSettings: '詳細設定',
      addTools: 'ツールを追加',
      sysPromptDefaultValue:
        '\n      <role>\n        あなたは親切なアシスタントであり、ユーザーの問題解決に特化したAIアシスタントです。\n        特定の分野が指定されている場合はその分野の専門知識に適応し、指定がない場合はジェネラリストとして対応してください。\n      </role>\n      <instructions>\n        1. ユーザーのリクエストを理解する。\n        2. 論理的なサブタスクに分解する。\n        3. 各サブタスクを順を追って実行し、思考過程を明示する。\n        4. 正確性と一貫性を検証する。\n        5. 最終結果を明確に要約する。\n      </instructions>',
      singleLineText: '単一行テキスト',
      multimodalModels: 'マルチモーダルモデル',
      textOnlyModels: 'テキストのみのモデル',
      allModels: 'すべてのモデル',
      codeExecDescription: '独自のPythonまたはJavaScriptロジックを記述します。',
      stringTransformDescription:
        'テキストの内容を変更します。現在サポートしている機能: テキストの分割または結合。',
      foundation: '基盤',
      tool: 'ツール',
      tools: 'ツール',
      dataManipulation: 'データ操作',
      flow: 'フロー',
      dialog: '対話',
      lastSavedAt: '最終保存日時',
      descriptionMessage: 'これは特定のタスクのためのエージェントです。',
      msgTip:
        '上流コンポーネントの変数の内容、または自分で入力したテキストを出力します。',
      loopDescription:
        'ループは現在のコンポーネントのループ回数の上限です。ループ回数がこの値を超えた場合、コンポーネントが現在のタスクを完了できないことを意味します。エージェントを再度最適化してください。',
      exitLoop: 'ループを抜ける',
      exitLoopDescription:
        '"break"と同等です。このノードには設定項目はありません。ループ本体がこのノードに到達すると、ループが終了します。',
      loopVariables: 'ループ変数',
      maximumLoopCount: '最大ループ回数',
      loopTerminationCondition: 'ループ終了条件',
      keenableSearch: 'Keenable',
      keenableSearchDescription:
        'AIエージェント向けに構築された検索API、Keenableを利用したWeb検索コンポーネントです。デフォルトではAPIキーなしで動作します(キー不要の無料プラン)。キーを追加するとレート制限が緩和されます。',
      keenableMode: '検索モード',
      keenableSite: 'サイト',
      keenableApiKeyTip:
        '任意項目です。キー不要の無料プランを使用する場合は空欄のままにしてください。',
      datacircleSortScore: 'Score',
      datacircleSortPrice: 'Price',
      datacircleSortProvider: 'Provider',
      youComFreshnessWeek: '過去1週間',
      youComFreshnessMonth: '過去1か月',
      youComFreshnessYear: '過去1年',
      youComApiKeyTip: '任意。空欄の場合はキーレスの無料枠を使用します。',
      perplexitySearch: 'Perplexity',
      perplexitySearchDescription:
        'Perplexity Search APIを使うWeb検索コンポーネント。各結果にはタイトル、URL、スニペットと、分かる場合は公開日が含まれます。APIキーが必要です。',
      perplexitySearchType: '検索タイプ',
      perplexitySearchTypeTip:
        'Webがデフォルトの検索タイプです。Fastは低レイテンシを優先します。',
      perplexitySearchTypeWeb: 'Web',
      perplexitySearchTypeFast: 'Fast',
      perplexityRecency: '新しさ',
      perplexityRecencyTip: '公開時期で結果を絞り込みます。',
      perplexityRecencyAny: '期間指定なし',
      perplexityRecencyHour: '過去1時間',
      perplexityRecencyDay: '過去1日',
      perplexityRecencyWeek: '過去1週間',
      perplexityRecencyMonth: '過去1か月',
      perplexityRecencyYear: '過去1年',
      perplexityDomainFilter: 'ドメインフィルター',
      perplexityDomainFilterTip:
        'ドメインをカンマ区切りで最大20件まで指定します。1回のリクエストではどちらか1つのモードだけを使います。検索対象のドメインだけを列挙するか（例："ragflow.io, docs.example.com"）、除外するドメインに "-" プレフィックスを付けて列挙します（例："-pinterest.com, -reddit.com"）。両方の混在は拒否されます。空欄の場合はWeb全体を検索します。',
      perplexityCountry: '国',
      perplexityCountryTip:
        'その国の結果を優先するために使う任意のISO 3166-1 alpha-2国コード（例：US）。',
      perplexityApiKeyTip:
        '必須。perplexity.ai/account/api/keys でAPIキーを作成してください。',
      sofyaSearch: 'Sofya',
      sofyaSearchDescription:
        'Sofyaを使うWeb検索コンポーネント。検索の深さに応じて、各結果ページのコンテンツ、または検索スニペットのみが返ります。APIキーが必要です。',
      sofyaSearchDepth: '検索の深さ',
      sofyaSearchDepthTip:
        'Basicは各結果ページのコンテンツを返します。Snippetsは検索スニペットのみを返すため、高速でコストも低くなります。',
      sofyaSearchDepthBasic: 'ページコンテンツ',
      sofyaSearchDepthSnippets: 'スニペットのみ',
      sofyaApiKeyTip: '必須。sofya.co でAPIキーを作成してください。',
      search1APISearch: 'Search1API',
      search1APISearchDescription:
        'Search1APIを使うWeb・ニュース検索コンポーネント。Google、Bing、Baidu、GitHub、arXiv、Reddit、YouTube、Hacker News、Reutersなどの検索サービスをカバーします。エージェントツールとしては、エージェントが呼び出しごとにチャンネルと検索サービスを選べます。APIキーが必要です。',
      search1APIChannelTip:
        'Webは一般のWebを、Newsはニュースソースを検索します。エージェントツールとしては、エージェントが呼び出しごとにチャンネルを切り替えられます。',
      search1APIChannelGeneral: 'Web',
      search1APIChannelNews: 'ニュース',
      search1APIService: '検索サービス',
      search1APIServiceTip:
        '選択したチャンネルのデフォルト検索サービス。エージェントツールとしては、エージェントが呼び出しごとにチャンネルが対応する別のサービスを選べます。',
      search1APIApiKeyTip: '必須。app.s1.dev でAPIキーを作成してください。',
      search1APICrawl: 'Search1APIクロール',
      search1APICrawlDescription:
        'Search1APIでWebページを読み取り、タイトルと全文を返します。APIキーが必要です。',
      search1APICrawlUrl: 'URL',
      search1APICrawlUrlTip:
        '読み取るページの絶対URL（HTTPまたはHTTPS）。エージェントツールとしては、エージェントがURLを指定します。',
      specStreamSearch: 'SpecStream',
      specStreamSearchDescription:
        'SpecStream Search APIでライブWebを検索し、タイトル、URL、スニペット付きのランク付けされた結果を返します。APIキーが必要です。',
      specStreamApiKeyTip: '必須。specstream.ai でAPIキーを作成してください。',
      specStreamPassages: 'パッセージ',
      specStreamPassagesTip:
        '上位の一致ページから抽出したテキストパッセージも返すため、別途取得する必要がありません。',
      specStreamExtract: 'SpecStream抽出',
      specStreamExtractDescription:
        'SpecStream Extract APIでWebページやドキュメント（PDF、Word、Excel）を読み取り、タイトルと本文を返します。APIキーが必要です。',
      specStreamExtractUrl: 'URL',
      specStreamExtractUrlTip:
        '読み取るページまたはドキュメントの絶対URL（HTTPまたはHTTPS）。エージェントツールとしては、エージェントがURLを指定します。',
      anySearchSearch: 'AnySearch',
      anySearchSearchDescription:
        'AnySearchによるWeb検索とバーティカル検索。一般のWeb結果のほか、金融、学術、コード、法律などの分野別検索ができます。APIキーなしで動作します。',
      anySearchDiscover: 'AnySearch Discover',
      anySearchDiscoverDescription:
        'AnySearchの現在のドメインと、各ドメインが受け付けるバーティカルタグとパラメータを一覧表示します。エージェントは有効なタグを選べます。',
      anySearchExtract: 'AnySearch Extract',
      anySearchExtractDescription:
        'AnySearch経由でWebページを1つ読み取り、そのテキストを返します。HTML、テキスト、JSON、Markdownに対応します（PDFやOfficeファイルは不可）。APIキーなしで動作します。',
      anySearchExtractUrl: 'URL',
      anySearchExtractUrlTip:
        '読み取るページの絶対URL（HTTPまたはHTTPS）。エージェントツールとしては、エージェントがURLを指定します。',
      anySearchApiKeyTip:
        '任意。AnySearchはキーなしで動作します。キーを追加すると自分のアカウントのクォータを使えます。サービスの制限が適用されます。',
      anySearchZone: 'ゾーン',
      anySearchZoneTip:
        '検索する地域。未設定の場合はAnySearchのデフォルトを使用します。エージェントツールとしては、エージェントが呼び出しごとにゾーンを選べます。',
      anySearchZoneUnset: '未設定',
      anySearchZoneIntl: '国際',
      anySearchZoneCn: '中国',
      anySearchLanguage: '言語',
      anySearchLanguageTip:
        '優先する結果の言語（en や zh-CN など）。空欄の場合はAnySearchのデフォルトを使用します。エージェントツールとしては、エージェントが呼び出しごとに言語を選べます。',
      datacircle: 'Datacircle',
      datacircleDescription:
        'Datacircleで最適なGTM APIを探します。すべてのAPIを一覧表示し、それぞれに最適なプロバイダーを確認し、すべてのプランを検索できます。APIキーは不要です。',
      datacircleApi: 'API',
      datacircleApiTip:
        'プランを一覧表示するAPI（Employee email や email-finder など）。これとクエリを空欄にすると、すべてのAPIとそのベストプランが一覧表示されます。エージェントツールとしては、エージェントが呼び出しごとにAPIを選びます。',
      datacircleSort: '並び替え',
      datacircleSortTip:
        'Scoreは最適なプランを先に表示します。Priceは1,000件あたりの価格が最も低いものを先に表示します。Providerは名前順です。エージェントツールとしては、エージェントが呼び出しごとに順序を変更できます。',
      youComSearch: 'You.com',
      youComSearchDescription:
        'You.com 独自のインデックスを使うWeb検索コンポーネント。各結果には単一のスニペットではなく、ページから抽出された文章が含まれます。デフォルトではAPIキーなしで動作します（キーレスの無料枠）。キーを追加するとレート制限が緩和されます。',
      youComFreshness: '新しさ',
      youComFreshnessTip: '公開時期で結果を絞り込みます。',
      youComFreshnessAny: '期間指定なし',
      youComFreshnessDay: '過去1日',
      channel: 'チャンネル',
      channelTip:
        'コンポーネントの入力に対してテキスト検索またはニュース検索を実行します',
      text: 'テキスト',
      news: 'ニュース',
      messageHistoryWindowSize: 'メッセージウィンドウサイズ',
      bGPT: 'BGPT',
      bGPTDescription:
        'BGPTを介して科学論文を検索し、全文研究から構造化されたエビデンス(手法、サンプルサイズ、限界、利益相反、データの入手可能性、盲点、反証プロンプト)を返します。無料プラン超過後はAPIキーを任意で使用できます。',
      bgptApiKey: 'APIキー',
      bgptApiKeyTip:
        '任意項目です。無料プラン(最初の50件)を使用する場合は空欄のままにしてください。',
      bgptDaysBack: '遡及日数',
      bgptDaysBackTip: '任意の期間フィルターです(例: 過去1年分なら365)。',
      gitHubDescription:
        'https://github.com/ からリポジトリを検索するコンポーネントです。Top Nで検索結果の件数を指定できます。',
      userId: 'ユーザーID',
      iteration: '反復',
      iterationDescription:
        '入力配列を反復処理し、各要素に対して定義されたロジックを実行するループコンポーネントです。',
      delimiterTip:
        '\nこの区切り文字は、入力テキストを複数のテキスト片に分割するために使用され、それぞれが各反復の入力項目として処理されます。',

      delimiterOptions: {
        comma: 'カンマ',
        lineBreak: '改行',
        tab: 'タブ',
        underline: 'アンダースコア',
        diagonal: 'スラッシュ',
        minus: 'ハイフン',
        semicolon: 'セミコロン',
      },

      addVariable: '変数を追加',
      variableSettings: '変数設定',
      systemPrompt: 'システムプロンプト',
      userPrompt: 'ユーザープロンプト',
      tagFile: 'タグファイル',
      tagFileTip:
        'チャンクごとに最大N個の関連タグを自動抽出し、検索精度を向上させます。XLSX、XLS、CSV、TXTファイルに対応し、テキストとタグの2列構成です。複数のタグはカンマで区切ってください。ヘッダーは不要です。タグ抽出には追加のトークンを消費する場合があります。抽出に失敗した場合、元のチャンクが保持されます。詳細は https://ragflow.io/docs/dataset_configuration#content-enhancement-configuration を参照してください。',
      tocDataSource: 'データソース',
      addCategory: 'カテゴリを追加',
      categoryName: 'カテゴリ名',
      nextStep: '次のステップ',
      variableExtractDescription:
        '会話全体を通じてユーザー情報をグローバル変数に抽出します',
      variableExtract: '変数',
      variables: '変数',
      variablesTip:
        '空の値を持つ明確なJSONキー変数を設定してください。例:\n      {\n        "UserCode":"",\n        "NumberPhone":""\n      }',
      datatype: 'HTTPリクエストのMIMEタイプ',
      insertVariableTip: '変数を入力/挿入',
      mergePath: 'パスをマージ',
      mergePathTip:
        '有効にすると、変数の直後にあるドット付きのサフィックスが、{node@result.name}のようなパスクエリにマージされます。',
      historyVersion: 'バージョン',

      version: {
        created: '作成日時',
        details: 'バージョン詳細',
        dsl: 'DSL',
        download: 'ダウンロード',
        loadFailed:
          'バージョンを読み込めませんでした。削除されている可能性があります',
        version: 'バージョン',
        select: 'バージョンが選択されていません',
        label: 'パイプラインのバージョン',
        latest: '最新バージョン',
        noPublished: '公開されたバージョンはありません',
        filterByAlias: 'エイリアスで絞り込む',
        alias: 'エイリアス',
        addAlias: 'エイリアスを追加',
        editAlias: 'エイリアスを編集',
        editAliasDescription:
          '後で素早く見つけられるよう、このバージョンに覚えやすいエイリアスを付けてください。',
        outdated:
          '設定されているパイプラインのバージョンは最新ではなく、自動では更新されません。',
        delete: 'バージョンを削除',
        deleteConfirmTitle: 'このバージョンを削除しますか？',
        deleteConfirmContent:
          'データセットやファイルが紐付けられているバージョンを削除すると、そのファイルは解析できなくなります。この操作は取り消せません。',
        deleteAgentConfirmContent:
          'このエージェントがWebサイトに埋め込まれている場合や外部トラフィックを処理している場合、最新の公開バージョンを削除するとライブサービスがロールバックまたは中断されます。現在のキャンバスには影響しません。この操作は取り消せません。',
        restore: '現在の下書きとして復元',
        restoreConfirmTitle:
          'このバージョンを現在のエージェントとして復元しますか？',
        restoreConfirmContent:
          '現在のエージェントのDSLはこのバージョンに置き換えられます。再度保存すると新しいバージョンが作成されます。',
      },
      canvas: 'キャンバス',

      setting: '設定',

      settings: {
        agentSetting: 'エージェント設定',
        title: 'タイトル',
        description: '説明',
        upload: 'アップロード',
        photo: '写真',
        permissions: '権限',
        permissionsTip: 'ここでチームメンバーの権限を設定できます。',
        me: '自分',
        team: 'チーム',
      },

      noMoreData: 'これ以上データはありません',
      searchAgentPlaceholder: 'エージェントを検索',

      footer: {
        profile: 'All rights reserved @ React',
      },

      layout: {
        file: 'ファイル',
        knowledge: 'ナレッジ',
        chat: 'チャット',
      },

      infor: '実行情報',
      knowledgeBasesTip:
        'このチャットアシスタントに関連付けるデータセットを選択するか、以下でデータセットIDを含む変数を選択してください。',
      knowledgeBaseVars: 'データセット変数',
      code: 'コード',
      codeDescription: '開発者が独自のPythonロジックを記述できるようにします。',
      dataOperations: 'データ操作',
      dataOperationsDescription:
        'Dataオブジェクトに対してさまざまな操作を実行します。',
      listOperations: 'リスト操作',
      listOperationsDescription: 'リストに対して操作を実行します。',
      variableAssigner: '変数代入',
      variableAssignerDescription:
        'このコンポーネントはDataオブジェクトに対して操作を実行します。Data内のキーと値の抽出、フィルタリング、編集などが含まれます。',
      variableAggregator: '変数集約',
      variableAggregatorDescription:
        '\nこの処理は、複数の分岐からの変数を1つの変数に集約し、下流ノードの設定を統一します。',
      inputVariables: '入力変数',
      openingSwitch: 'オープニングメッセージ切り替え',
      openingCopy: 'オープニングメッセージ',
      openingSwitchTip:
        'ユーザーには最初にこのウェルカムメッセージが表示されます。',
      modeTip: 'モードはワークフローの開始方法を定義します。',
      mode: 'モード',
      conversational: '会話型',
      task: 'タスク',
      beginInputTip:
        'ここで定義した入力パラメータは、下流のワークフロー内のコンポーネントからアクセスできます。',
      query: 'クエリ変数',
      switchPromptMessage:
        'プロンプトの内容が変更されます。既存のプロンプトを破棄してよろしいですか?',
      queryRequired: 'クエリは必須です',
      highlight: 'ハイライト',
      highlightTip:
        '取得したチャンク内で一致した単語をマークします。ハイライトテキストは各チャンクと一緒に返されます。',
      queryTip: '使用する変数を選択してください',
      agent: 'エージェント',
      addAgent: 'エージェントを追加',
      agentDescription:
        '推論、ツール利用、マルチエージェント連携を備えたエージェントコンポーネントを構築します。',
      maxRecords: '最大レコード数',
      createAgent: 'エージェントフロー',
      stringTransform: 'テキスト処理',
      userFillUp: '応答待ち',
      userFillUpDescription:
        'ワークフローを一時停止し、ユーザーからのメッセージを待ってから処理を続行します。',
      codeExec: 'コード',
      tavilySearch: 'Tavily検索',
      tavilySearchDescription: 'Tavilyサービスによる検索結果です。',
      queritSearch: 'Querit検索',
      queritSearchDescription:
        'QueritでWebを検索し、エージェント向けにソース付きの結果を返します。',
      queritContents: 'Queritコンテンツ',
      queritContentsDescription:
        'QueritでWebページをクロールし、そのコンテンツを返します。',
      tavilyExtract: 'Tavily抽出',
      tavilyExtractDescription: 'Tavily Extract',
      log: 'ログ',
      management: '管理',
      import: 'インポート',
      export: 'エクスポート',
      seconds: '秒',
      subject: '件名',
      tag: 'タグ',
      tagPlaceholder: 'タグを入力してください',
      descriptionPlaceholder: '説明を入力してください',
      line: '単一行テキスト',
      paragraph: '段落テキスト',
      options: 'ドロップダウン選択肢',
      file: 'ファイルアップロード',
      integer: '数値',
      boolean: '真偽値',
      object: 'JSONオブジェクト',

      logTimeline: {
        begin: '開始準備中',
        agent: 'エージェントが思考中です',
        userFillUp: 'あなたの入力を待っています',
        retrieval: 'ナレッジを検索中です',
        message: 'エージェントの発言',
        awaitResponse: 'あなたの入力を待っています',
        switch: '最適な分岐を選択中です',
        iteration: 'バッチ処理中です',
        categorize: '情報を分類中です',
        code: 'スクリプトを実行中です',
        textProcessing: 'テキストを整形中です',
        tavilySearch: 'Web検索中です',
        queritSearch: 'QueritでWebを検索中',
        queritContents: 'QueritでWebページを読み取り中',
        anySearchSearch: 'AnySearchで検索中',
        anySearchDiscover: 'AnySearchのバーティカルを検索中',
        anySearchExtract: 'AnySearchでページを読み取り中',
        tavilyExtract: 'ページを読み込み中です',
        exeSQL: 'データベースに問い合わせ中です',
        google: 'Web検索中です',
        wikipedia: 'Wikipediaを検索中です',
        googleScholar: '論文検索中です',
        gitHub: 'GitHubを検索中です',
        email: 'メールを送信中です',
        httpRequest: 'APIを呼び出し中です',
        wenCai: '金融データに問い合わせ中です',
      },

      goto: '失敗時の分岐',
      comment: 'デフォルト値',
      sqlStatement: 'SQL文',
      sqlStatementTip:
        'ここにSQLクエリを記述します。変数、生のSQL、または変数構文を使った両方の組み合わせを使用できます。',
      frameworkPrompts: 'フレームワーク',
      release: '公開',
      production: '本番環境',
      productionTooltip:
        'このバージョンは本番環境に公開されています。APIまたは埋め込みページからアクセスできます。',
      confirmPublish: '公開を確認',
      publishIngestionPipeline:
        'この取り込みパイプラインを公開しようとしています。',
      publishAgent: 'このエージェントを公開しようとしています',
      linkedDataset: 'リンクされたデータセット:',
      lastPublished: '最終公開日時',
      createFromBlank: '空白から作成',
      createFromTemplate: 'テンプレートから作成',
      importJsonFile: 'JSONファイルをインポート',
      duplicate: '複製',
      copyOfAgentName: '{{name}} (コピー)',
      ceateAgent: 'ワークフロー',
      createPipeline: '取り込みパイプライン',
      createIngestionPipeline: '取り込みパイプラインを作成',
      createWorkflow: 'ワークフローを作成',
      createDialogDescription: '続けるにはフォームを入力してください。',
      createCompilationOperator: 'コンパイル演算子を作成',
      tabList: {
        ingestionPipeline: '取り込みパイプライン',
        compilationOperator: 'コンパイルオペレーター',
        workflow: 'ワークフロー',
      },
      chooseAgentType: 'エージェントタイプを選択',
      parser: 'パーサー',
      parserDescription:
        '後続処理のために、ファイルから生のテキストと構造を抽出します。',
      tokenizer: 'インデクサー',
      nodeFormInvalid: '設定が無効です。先に修正してください',
      apiKeyRequired: 'APIキーを入力してください',
      apiKeyMissing: 'APIキーが設定されていません。先に入力してください',
      agentToolsMissing: 'エージェントツールに空のエントリが含まれています',
      agentModelMissing: 'モデルが選択されていません。先に選択してください',
      extractorModelMissing: 'モデルが選択されていません。先に選択してください',
      extractorKeywordsTopNMissing:
        '自動キーワードが有効です。抽出するキーワードの数を設定してください（1以上）',
      extractorQuestionsTopNMissing:
        '自動質問が有効です。生成する質問の数を設定してください（1以上）',
      extractorTagsTopNMissing:
        '自動タグが有効です。タグの数を設定してください（1以上）',
      extractorTagFileMissing:
        '自動タグが有効です。先にタグファイルを選択してください',
      retrievalDatasetMissing:
        'データセットが選択されていません。先に選択してください',
      retrievalMemoryMissing:
        'メモリが選択されていません。先に選択してください',
      checklist: 'チェックリスト',
      checklistEmpty: '問題は見つかりませんでした',
      checklistTitle: '以下の問題が実行または公開に影響する可能性があります',
      loopRowsIncomplete: 'ループ変数と終了条件を入力してください',
      iterationOutputsIncomplete:
        'イテレーションの出力名と参照を入力してください',
      issueNotConnected: 'このステップはどこにも接続されていません',
      issueVariableInvalid: '無効な変数：{{variable}}',
      memoryUnavailable:
        '選択されたメモリは利用できません（削除されています）。再選択してください',
      retrievalTemplateDatasetHint:
        'このテンプレートには、データセットが紐付けられていない検索ステップが {{num}} 件含まれています。下で1つ選ぶとすべてに適用されます。作成後、エージェント上で各検索を個別に調整することもできます。',
      retrievalTemplateMemoryHint:
        'このテンプレートには、メモリが紐付けられていない検索ステップが {{num}} 件含まれています。下でメモリを選ぶとすべてに適用されます。作成後、エージェント上で各検索を個別に調整することもできます。',
      retrievalDatasetRequired: '先にナレッジベースを選択してください',
      retrievalMemoryRequired: '先にメモリを選択してください',
      tokenizerDescription:
        '選択した検索方法に応じて、テキストを必要なデータ構造(埋め込み検索の場合はベクトル埋め込みなど)に変換します。',
      generalChunkerDescription:
        'ほとんどのドキュメントタイプに対応する汎用的なチャンク方法。チャンクサイズ、オーバーラップ、コンテキストを柔軟に制御できます。',
      tokenChunker: 'トークンチャンカー',
      tokenChunkerDescription:
        'トークン長に基づいてテキストをチャンクに分割します。区切り文字やオーバーラップをオプションで指定できます。',
      titleChunkerDescription:
        '見出しの階層構造に基づいてドキュメントをセクションに分割します。正規表現ルールで見出しレベルを定義し、階層モードまたはグループモードを選択してチャンクの構成方法を制御します。',
      titleChunker: 'タイトルチャンカー',
      manualChunkerDescription:
        '製品マニュアルやユーザーガイドのようなマニュアル形式のドキュメント向けのチャンク方法。関連するコンテキストを保持しながら構造を意識して分割します。',
      oneChunkerDescription: 'このチャンカーには追加の設定は不要です。',
      qAChunkerDescription: 'このチャンカーには追加の設定は不要です。',
      tableChunkerDescription: 'このチャンカーには追加の設定は不要です。',
      pageChunkerDescription: 'このチャンカーには追加の設定は不要です。',
      extractor: '抽出器',
      extractorDescription:
        'LLMを使用して、ドキュメントチャンクから要約や分類などの構造化された知見を抽出します。',
      compiler: 'コンパイル',
      compilerDescription:
        'ナレッジコンパイルテンプレートを使用して、ドキュメントチャンクを構造化された成果物にコンパイルします。',
      outputFormat: '出力形式',
      fileFormats: 'ファイル形式',

      fileFormatOptions: {
        pdf: 'PDF',
        spreadsheet: 'スプレッドシート',
        image: '画像',
        email: 'メール',
        markdown: 'Markdown',
        'text&code': 'テキスト・コード',
        html: 'HTML',
        doc: 'DOC',
        docx: 'DOCX',
        slides: 'PPTX',
        audio: '音声',
        video: '動画',
      },
      addFileType: 'ファイルタイプを追加',
      atLeastOneFileType: 'ファイルタイプが少なくとも1つ必要です',

      fields: 'フィールド',
      addParser: 'パーサーを追加',
      rule: 'ルール',
      addRule: 'ルールを追加',
      group: 'グループ',
      hierarchy: '階層',
      addRegularExpressions: '正規表現を追加',
      regularExpressions: '正規表現',
      overlappedPercent: 'オーバーラップ率 (%)',
      searchMethod: '検索方法',
      searchMethodTip:
        'コンテンツの検索方法(全文検索、埋め込み検索、またはその両方)を定義します。\nインデクサーは、選択した方法に対応するデータ構造でコンテンツを保存します。',
      parserMethod: 'PDFパーサー',
      tableResultType: 'テーブル結果タイプ',
      markdownImageResponseType: 'Markdown画像レスポンスタイプ',
      systemPromptPlaceholder:
        '画像解析用のシステムプロンプトを入力してください。空欄の場合はシステムのデフォルト値が使用されます',
      running: '実行中',
      summary: '要約',
      keywords: 'キーワード',
      questions: '質問',
      metadata: 'メタデータ',
      toc: 'PageIndex',
      fieldName: '出力先フィールド',
      enableSummary: '要約を有効にする',
      useBuiltInTemplate: '組み込みテンプレートを使う',

      prompts: {
        system: {
          keywords:
            '役割\nあなたはテキストアナライザーです。\n\nタスク\n与えられたテキストコンテンツから最も重要なキーワード/フレーズを抽出してください。\n\n要件\n- テキストコンテンツを要約し、上位5つの重要なキーワード/フレーズを挙げてください。\n- キーワードは、与えられたテキストコンテンツと同じ言語で記述してください。\n- キーワードは半角英数カンマ(,)で区切ってください。\n- キーワードのみを出力してください。',
          questions:
            '役割\nあなたはテキストアナライザーです。\n\nタスク\n与えられたテキストコンテンツについて3つの質問を提案してください。\n\n要件\n- テキストコンテンツを理解・要約したうえで、上位3つの重要な質問を提案してください。\n- 質問同士の意味が重複しないようにしてください。\n- 質問はテキストの主要な内容をできる限り網羅するようにしてください。\n- 質問は、与えられたテキストコンテンツと同じ言語で記述してください。\n- 1行につき1つの質問としてください。\n- 質問のみを出力してください。',
          summary:
            '正確な要約者として振る舞ってください。あなたのタスクは、提供されたコンテンツについて、簡潔でありながら原文に忠実な要約を作成することです。\n\n重要な指示:\n1. 正確性: 与えられた情報のみに厳密に基づいて要約してください。明示的に述べられていない新たな事実、結論、解釈を加えないでください。\n2. 言語: 要約は原文と同じ言語で記述してください。\n3. 客観性: 内容の本来の意図とトーンを保ちながら、偏りなく要点を提示してください。主観的な意見を加えないでください。\n4. 簡潔性: 些末な詳細や余分な表現を省き、最も重要なアイデアに焦点を当ててください。',
          metadata:
            '与えられたコンテンツから重要な構造化情報を抽出してください。余分なテキストを含まない、有効なJSON文字列のみを出力してください。重要な構造化情報が見つからない場合は、空のJSONオブジェクト({})を出力してください。\n\n重要な構造化情報には、氏名、日付、場所、出来事、重要な事実、数値データ、その他抽出可能なエンティティなどが含まれます。',
          toc: '',
        },

        user: {
          keywords: 'テキストコンテンツ\n[ここにテキストを挿入]',
          questions: 'テキストコンテンツ\n[ここにテキストを挿入]',
          summary: '要約対象テキスト:\n[ここにテキストを挿入]',
          metadata: 'コンテンツ: [ここにコンテンツを挿入]',
          toc: '[ここにテキストを挿入]',
        },
      },

      cancel: 'キャンセル',
      swicthPromptMessage:
        'プロンプトの内容が変更されます。既存のプロンプトを破棄してよいか確認してください。',

      tokenizerSearchMethodOptions: {
        full_text: '全文検索',
        embedding: '埋め込み',
      },

      filenameEmbeddingWeight: 'ファイル名埋め込みの重み',

      tokenizerFieldsOptions: {
        text: '処理済みテキスト',
        keywords: 'キーワード',
        questions: '質問',
        summary: '拡張コンテキスト',
      },

      imageParseMethodOptions: {
        ocr: 'OCR',
      },

      structuredOutput: {
        configuration: '設定',
        structuredOutput: '構造化出力',
      },

      operations: '操作',

      operationsOptions: {
        selectKeys: 'キーを選択',
        literalEval: 'リテラル評価',
        combine: '結合',
        filterValues: '値をフィルタ',
        appendOrUpdate: '追加または更新',
        removeKeys: 'キーを削除',
        renameKeys: 'キー名を変更',
      },

      ListOperationsOptions: {
        nth: 'N番目',
        head: '先頭',
        tail: '末尾',
        sort: '並べ替え',
        filter: 'フィルタ',
        dropDuplicates: '重複を削除',
      },

      sortMethod: '並べ替え方法',
      strictMode: '厳格モード',
      strictModeTip:
        'オフの場合は緩やかな動作となり、無効なnに対して空の結果を返します。オンの場合は厳格な動作となり、範囲外のnに対してエラーを発生させます。',

      SortMethodOptions: {
        asc: '昇順',
        desc: '降順',
      },

      variableAssignerLogicalOperatorOptions: {
        overwrite: '上書き',
        clear: 'クリア',
        set: '設定',
        add: '加算',
        subtract: '減算',
        multiply: '乗算',
        divide: '除算',
        append: '追加',
        extend: '拡張',
        removeFirst: '先頭を削除',
        removeLast: '末尾を削除',
      },
      variableAssignerVariableMissing: '変数は必須です',
      variableAssignerOperatorMissing: '演算子は必須です',
      variableAssignerParameterMissing: 'パラメータは必須です',

      webhook: {
        name: 'Webhook',
        endpoint: 'エンドポイント',
        testEndpoint: 'エンドポイントをテスト',
        personalUrl: '個人用Webhook URL',
        credentialDescription:
          'このURLを知っている人は誰でも、あなたとしてエージェントを実行できます。秘密にしてください。新しいURLを作成すると古いURLは無効になります。',
        createCredential: 'URLを作成または更新',
        revokeCredential: '自分のURLを無効化',
        credentialCreated:
          'Webhook URLを作成しました。今すぐコピーして保存してください。このページを離れると再表示されません。',
        credentialRevoked: 'Webhook URLを無効化しました。',
        credentialRequestFailed: 'Webhook URLを更新できませんでした。',
        revokeCredentialTitle: 'Webhook URLを無効化しますか？',
        revokeCredentialDescription:
          'このURLを使ったリクエストは動作しなくなります。新しいURLはいつでも作成できます。',
        methods: 'メソッド',
        contentTypes: 'コンテンツタイプ',
        security: 'セキュリティ',
        schema: 'スキーマ',
        response: 'レスポンス',
        executionMode: '実行モード',
        executionModeTip:
          '即時応答: リクエストの検証後、システムは直ちに確認応答を返し、ワークフローはバックグラウンドで非同期に実行を継続します。/最終応答: ワークフローの実行が完了した後にのみ、システムはレスポンスを返します。',
        authMethods: '認証方法',
        authType: '認証タイプ',
        allowAnonymous: '匿名アクセスを許可',
        allowAnonymousTip:
          'これを有効にすると、このWebhook URLを知っている誰でもエージェントを実行できるようになります。',
        limit: 'リクエスト頻度制限',
        per: '期間',
        maxBodySize: '最大ボディサイズ',
        ipWhitelist: 'IPホワイトリスト',
        tokenHeader: 'トークンヘッダー',
        tokenValue: 'トークン値',
        username: 'ユーザー名',
        password: 'パスワード',
        algorithm: 'アルゴリズム',
        secret: 'シークレット',
        issuer: '発行者',
        audience: 'オーディエンス',
        requiredClaims: '必須クレーム',
        header: 'ヘッダー',
        status: 'ステータス',
        headersTemplate: 'ヘッダーテンプレート',
        bodyTemplate: 'ボディテンプレート',
        basic: 'Basic',
        bearer: 'Bearer',
        apiKey: 'APIキー',
        queryParameters: 'クエリパラメータ',
        headerParameters: 'ヘッダーパラメータ',
        requestBodyParameters: 'リクエストボディパラメータ',
        immediately: '即時応答',
        streaming: '最終応答',
        overview: '概要',
        logs: 'ログ',
        agentStatus: 'エージェントステータス:',
      },

      saveToMemory: 'メモリーに保存',
      retrievalFrom: '検索元',
      state: '状態',
      number: '数値',
      latestDate: '最新日付',
      createDate: '作成日',
      noDataToExport: 'エクスポートするデータがありません',
      success: '成功',
      failed: '失敗',
    },

    footer: {
      profile: 'All rights reserved @ React',
    },

    layout: {
      file: 'ファイル',
      knowledge: 'ナレッジ',
      chat: 'チャット',
    },

    language: {
      english: '英語',
      chinese: '中国語',
      russian: 'ロシア語',
      bulgarian: 'ブルガリア語',
      arabic: 'アラビア語',
      turkish: 'トルコ語',
      korean: '韓国語',
      spanish: 'スペイン語',
      french: 'フランス語',
      german: 'ドイツ語',
      japanese: '日本語',
      vietnamese: 'ベトナム語',
      dutch: 'オランダ語',
      slovak: 'スロバキア語',
      czech: 'チェコ語',
    },

    admin: {
      loginTitle: '管理コンソール',
      title: 'RAGFlow',
      confirm: '確認',
      close: '閉じる',
      yes: 'はい',
      no: 'いいえ',
      delete: '削除',
      cancel: 'キャンセル',
      reset: 'リセット',
      import: 'インポート',
      description: '説明',
      noDescription: '説明なし',
      none: 'なし',

      resourceType: {
        dataset: 'データセット',
        chat: 'チャット',
        agent: 'エージェント',
        search: '検索',
        file: 'ファイル',
        team: 'チーム',
        memory: 'メモリー',
      },

      permissionType: {
        enable: '有効化',
        read: '読み取り',
        write: '書き込み',
        share: '共有',
      },

      serviceStatus: 'サービス',
      userManagement: 'ユーザー',
      sandboxSettings: 'サンドボックス',
      registrationWhitelist: 'ホワイトリスト',
      roles: 'ロール',
      monitoring: 'モニタリング',

      sandboxSettingsPage: {
        description:
          'コード実行サンドボックスのプロバイダーを設定します。このサンドボックスは、エージェントのCodeコンポーネントで使用されます。',
        providerSelection: 'プロバイダー選択',
        providerSelectionDescription:
          'コード実行用のサンドボックスプロバイダーを選択してください',
        namedProviderConfiguration: '{{name}} の設定',
        namedProviderConfigurationDescription:
          '{{name}} の接続設定を構成します。',
        saveConfiguration: '設定を保存',
        saving: '保存中...',

        testConnectionResultModal: {
          title: '接続テスト結果',
          testing: 'サンドボックスプロバイダーへの接続をテスト中です...',
          success: 'サンドボックスプロバイダーへの接続に成功しました',
          failed: 'サンドボックスプロバイダーへの接続に失敗しました',
          exitCode: '終了コード',
          executionTime: '実行時間',
          stdout: '標準出力',
          stderr: 'エラー出力 / スタックトレース',
        },

        testConnection: '接続をテスト',
        testing: 'テスト中...',
      },

      selectFile: 'ファイルを選択',
      noFileSelected: 'ファイルが選択されていません',
      back: '戻る',
      active: '有効',
      inactive: '無効',
      enable: '有効化',
      disable: '無効化',
      all: 'すべて',
      actions: '操作',
      newUser: '新規ユーザー',
      email: 'メールアドレス',
      name: '名前',
      nickname: 'ニックネーム',
      nicknameMaxLength: '名前は100文字以内で入力してください',
      status: 'ステータス',
      id: 'ID',
      serviceType: 'サービスタイプ',
      host: 'ホスト',
      port: 'ポート',
      role: 'ロール',
      user: 'ユーザー',
      userType: 'ユーザータイプ',
      superuser: 'スーパーユーザー',
      normalUser: '一般',
      createTime: '作成日時',
      lastLoginTime: '最終ログイン日時',
      lastUpdateTime: '最終更新日時',
      isAnonymous: '匿名',
      isSuperuser: 'スーパーユーザー',
      deleteUser: 'ユーザーを削除',
      deleteUserConfirmation: 'このユーザーを削除してもよろしいですか？',
      createNewUser: '新規ユーザーを作成',
      changePassword: 'パスワードを変更',
      newPassword: '新しいパスワード',
      confirmNewPassword: '新しいパスワード（確認）',
      password: 'パスワード',
      confirmPassword: 'パスワード（確認）',
      invalidEmail: '有効なメールアドレスを入力してください！',
      passwordRequired: 'パスワードを入力してください！',
      passwordMinLength: 'パスワードは8文字を超える必要があります。',
      confirmPasswordRequired: 'パスワードの確認を入力してください！',
      confirmPasswordDoNotMatch: '入力されたパスワードが一致しません！',
      read: '読み取り',
      write: '書き込み',
      share: '共有',
      create: '作成',
      extraInfo: '追加情報',
      serviceDetail: 'サービス {{name}} の詳細',
      taskExecutorDetail: 'タスクエグゼキューターの詳細',
      whitelistManagement: 'ホワイトリスト管理',
      exportAsExcel: 'Excel形式でエクスポート',
      importFromExcel: 'Excelをインポート',
      createEmail: 'メールアドレスを作成',
      deleteEmail: 'メールアドレスを削除',
      editEmail: 'メールアドレスを編集',
      deleteWhitelistEmailConfirmation:
        'このメールアドレスをホワイトリストから削除してもよろしいですか？この操作は元に戻せません。',
      importWhitelist: 'ホワイトリストをインポート（Excel）',
      importSelectExcelFile: 'Excelファイル（.xlsx）',
      importOverwriteExistingEmails: '既存のメールアドレスを上書き',
      importValidExcelFile: '有効なExcelファイルを選択してください',
      importFileRequired: 'インポートするファイルを選択してください',
      importFileTips:
        'ファイルには、<code>email</code>という名前のヘッダー列を1つだけ含める必要があります。',
      chunkNum: 'チャンク数',
      docNum: 'ドキュメント数',
      tokenNum: '使用トークン数',
      language: '言語',
      createDate: '作成日',
      updateDate: '更新日',
      permission: '権限',
      agentTitle: 'エージェントタイトル',
      newRole: '新規ロール',
      addNewRole: '新規ロールを追加',
      roleName: 'ロール名',
      roleNameRequired: 'ロール名は必須です',
      resources: 'リソース',
      editRoleDescription: 'ロールの説明を編集',
      deleteRole: 'ロールを削除',
      deleteRoleConfirmation:
        'このロールを削除してもよろしいですか？この操作は元に戻せません。',
      alive: '稼働中',
      timeout: 'タイムアウト',
      fail: '失敗',
    },

    skills: {
      title: 'スキル',
      selectSpace: 'スキルスペースを選択して開始してください',
      spacePlaceholder: 'スペース名を入力してください',
      createSpace: 'スキルスペースを作成',
      createSpaceTitle: '新しいスキルスペースを作成',
      createSpaceDescription:
        'スキルを整理・管理するための新しいスペースを作成します。',
      spaceName: 'スペース名',
      spaceNamePlaceholder: '例: my-space',
      spaceNameRequired: 'スペース名を入力してください',
      noSpaces:
        'スキルスペースがまだありません。最初のスペースを作成しましょう。',
      enterSpace: '開く',
      spaceCreated: 'スキルスペースを作成しました',
      spaceUpdated: 'スキルスペースの名前を変更しました',
      spaceDeleted: 'スキルスペースを削除しました',
      fetchError: 'スキルの取得に失敗しました',
      deleteSpaceTitle: 'スキルスペースを削除',
      deleteSpaceDescription:
        'このスキルスペースを削除してもよろしいですか？この操作は取り消せず、このスペース内のすべてのスキルが完全に削除されます。',
      deleteSpaceName: 'スペース名',
      deleteSelectedTitle: '選択したスペースを削除',
      deleteSelectedDescription:
        '選択した {{count}} 件のスペースを削除してもよろしいですか？この操作は取り消せません。',
      renameSpaceTitle: 'スキルスペースの名前を変更',
      renameSpaceDescription:
        'このスキルスペースの新しい名前を入力してください。',
      uploadSuccess: 'スキルをアップロードしました',
      uploadError: 'スキルのアップロードに失敗しました',
      deleteSuccess: 'スキルを削除しました',
      deleteError: 'スキルの削除に失敗しました',
      skillExists:
        'この名前のスキルは既に存在します。先に削除するか、別の名前を使用してください。',
      uploadSkill: 'スキルをアップロード',
      searchPlaceholder: 'スキルを検索...',
      noSkills:
        'スキルがまだありません。最初のスキルをアップロードしてください。',
      noSearchResults: '検索条件に一致するスキルがありません',
      filesCount: '{{count}} 件のファイル',
      foldersCount: '{{count}} 件のフォルダ',
      pageInfo: '{{total}} ページ中 {{current}} ページ目',
      totalSkills: '合計 {{total}} 件のスキル',
      space: 'スペース',
      sortAsc: '昇順に並び替え',
      sortDesc: '降順に並び替え',
      backToSkills: 'スキル一覧に戻る',
      selectFileToView: '表示するファイルを選択してください',
      skillName: 'スキル名',
      skillNamePlaceholder: '例: my-awesome-skill',
      skillNameHelp: '使用できるのは英数字、ハイフン、アンダースコアのみです',
      name: '名前',
      description: '説明',
      source: 'ソース',
      version: 'バージョン',
      skillVersion: 'バージョン',
      skillVersionPlaceholder: '例: 1.0.0',
      versionFormatHelp:
        'バージョンはsemver形式で指定してください（例: 1.0.0）',
      versionRequired: 'バージョンは必須です',
      versionExists: 'このバージョンは既に存在します',
      selectFilesOrFolder: 'ファイルまたはフォルダを選択',
      uploadDescription:
        'スキルファイルをアップロードします。ファイルをドラッグ＆ドロップするか、フォルダを選択してください。',
      selectFolder: 'フォルダを選択',
      dragFilesHint: 'または、以下にファイルをドラッグしてください',
      dragFilesTitle: 'スキルフォルダをここにドラッグ',
      dragFilesDescription:
        'スキルフォルダをここにドラッグ＆ドロップするか、下の「フォルダを選択」ボタンを使用してください。',
      filesSelected: '{{count}} 件のファイルを選択しました',
      uploading: 'アップロード中...',
      files: 'ファイル',
      noFiles: 'ファイルがありません',
      versionHistory: 'バージョン履歴',
      selectVersion: 'プレビューするバージョンを選択',
      latest: '最新',

      metadata: {
        basic: '基本情報',
        emoji: '絵文字',
        skillKey: 'スキルキー',
        always: '常に有効',
        primaryEnv: '主要な環境変数',
        requires: '要件',
        requiredBins: '必須バイナリ',
        requiredEnv: '必須環境変数',
        anyBins: 'いずれか1つが必須',
        install: '依存関係',
        links: 'リンク',
        homepage: 'ホームページ',
        repository: 'リポジトリ',
        documentation: 'ドキュメント',
      },

      validation: {
        missing_skill_md:
          '無効なスキルです: SKILL.mdが見つかりません。スキルディレクトリに有効なSKILL.mdファイルが含まれていることを確認してください。',
        invalid_frontmatter:
          '無効なスキルです: SKILL.mdには有効なフロントマター（---で開始・終了する）が必要です。',
        missing_name:
          '無効なスキルです: SKILL.mdのフロントマターには「name」フィールドが必要です。',
        invalid_name_format:
          '無効なスキルです: 「name」は小文字かつURLセーフ（英数字とハイフンのみ）である必要があります。',
        invalid_version:
          '無効なスキルです: 「version」は有効なsemver形式である必要があります（例: 1.0.0）。',
        invalid_metadata:
          '無効なスキルです: メタデータに無効なフィールドが含まれています。',
        invalid_file_type:
          '無効なスキルです: テキスト形式のファイルのみ使用できます。',
        invalid_path:
          '無効なスキルです: ファイルパスに無効な文字が含まれています。',
        file_too_large:
          '無効なスキルです: 個々のファイルサイズが5MBの上限を超えています。',
        total_size_exceeded:
          '無効なスキルです: 合計バンドルサイズが50MBの上限を超えています。',
        no_files:
          'ファイルが選択されていません。スキルフォルダを選択してください。',
        noValidFiles:
          '有効なファイルが見つかりません。選択内容を確認してください。',
        junkFilesFound:
          '一時ファイル（.DS_Storeなど）が検出されました。アップロード前に削除してください。',
        read_failed:
          '無効なスキルです: SKILL.mdファイルの読み込みに失敗しました。',
        invalid: '無効なスキル形式です。',
        valid: '有効なスキル形式です。アップロードできます。',
        versionExists:
          'このバージョンは既に存在します。別のバージョン番号を使用してください。',
        error: '検証に失敗しました',
      },

      parsedMetadata: 'SKILL.mdから読み取ったメタデータ:',
      addSkill: 'スキルを追加',
      upload: 'アップロード',
      importFromGit: 'Gitからインポート',
      gitPlatform: 'プラットフォーム',
      repoUrl: 'リポジトリURL',
      repoUrlHelp: 'パスを含むリポジトリURLにも対応しています',
      accessToken: 'アクセストークン',
      githubTokenHelp:
        'プライベートリポジトリの利用や、レート制限の緩和（5000リクエスト/時間）に使用します',
      giteeTokenHelp:
        'プライベートリポジトリの利用や、レート制限の緩和（2000リクエスト/時間）に使用します',
      rateLimitInfo: 'レート制限について',
      githubRateLimit:
        'パブリックリポジトリ: IPごとに60リクエスト/時間。トークンを使用すると5000リクエスト/時間になります。',
      giteeRateLimit:
        'パブリックリポジトリ: IPごとに1000リクエスト/時間。トークンを使用すると2000リクエスト/時間になります。',
      import: 'インポート',
      importing: 'インポート中...',
      configureSearch: '検索設定',
    },

    memory: {
      taskLogDialog: {
        title: 'メモリー',
        startTime: '開始時刻',
        status: 'ステータス',
        details: '詳細',
        success: '成功',
        running: '実行中',
        failed: '失敗',
      },

      messages: {
        forget: '忘却',
        forgetMessageTip: '忘却してもよろしいですか？',
        messageDescription:
          'メモリー抽出は、詳細設定のプロンプトと温度の設定に基づいて行われます。',
        copied: 'コピーしました！',
        contentEmbed: 'コンテンツ埋め込み',
        content: 'コンテンツ',
        delMessageWarn:
          '忘却すると、このメッセージはエージェントから取得されなくなります。',
        forgetMessage: 'メッセージを忘却',
        sessionId: 'セッションID',
        agent: 'エージェント',
        type: '種類',
        validDate: '有効期限',
        forgetAt: '忘却日時',
        source: 'ソース',
        enable: '有効',
        action: '操作',
      },

      config: {
        titleDescription:
          'メモリの設定はここで更新できます。LLMとプロンプトの設定もこちらで行います。',
        descriptionPlaceholder: 'メモリーの説明を入力してください',
        memorySizeTooltip:
          '各メッセージのコンテンツ＋埋め込みベクトルを対象とします（≈ コンテンツ + 次元数 × 8バイト）。\n例: 1024次元の埋め込みを持つ1KBのメッセージは約9KBを使用します。デフォルトの5MB上限では、約500件のメッセージを保持できます。',
        avatar: 'アバター',
        description: '説明',
        memorySize: 'メモリーサイズ',
        advancedSettings: '詳細設定',
        permission: '権限',
        onlyMe: '自分のみ',
        team: 'チーム',
        storageType: 'ストレージタイプ',
        storageTypePlaceholder: 'ストレージタイプを選択してください',
        forgetPolicy: '忘却ポリシー',
        temperature: '温度',
        systemPrompt: 'システムプロンプト',
        systemPromptPlaceholder: 'システムプロンプトを入力してください',
        userPrompt: 'ユーザープロンプト',
        userPromptPlaceholder: 'ユーザープロンプトを入力してください',
      },

      sideBar: {
        messages: 'メッセージ',
      },
    },

    skillSearch: {
      configTitle: 'スキル検索の設定',
      configDesc: 'スキルのインデックス作成と検索方法を設定します',
      embeddingModel: '埋め込みモデル',
      embeddingModelPlaceholder: '埋め込みモデルを選択してください',
      vectorSimilarityWeight: 'ベクトル類似度の重み',
      similarityThreshold: '類似度しきい値',
      topK: '上位K件の結果',
      indexFields: 'インデックス対象フィールド',
      indexFieldsDesc: '検索インデックスに含めるフィールドを選択してください',
      fieldName: '名前',
      fieldNameDesc: 'スキル名',
      fieldTags: 'タグ',
      fieldTagsDesc: 'スキルのタグ',
      fieldDescription: '説明',
      fieldDescriptionDesc: 'スキルの説明',
      fieldContent: 'コンテンツ',
      fieldContentDesc: 'スキルのコンテンツ（README等）',
      weight: '重み',
      pureKeyword: 'キーワードのみ',
      pureVector: 'ベクトルのみ',
      hybrid: 'ハイブリッド',
      keyword: 'キーワード',
      vector: 'ベクトル',
      keywordOnly: 'キーワードのみ',
      balanced: 'バランス',
      vectorOnly: 'ベクトルのみ',
      reindex: 'すべて再インデックス',
      reindexing: '再インデックス中...',
      reindexSuccess: '再インデックスしました',
      reindexError: 'スキルの再インデックスに失敗しました',
      pleaseSelectEmbeddingModel: '埋め込みモデルを選択してください',
      saveSuccess: '保存しました',
      saveError: '保存に失敗しました',
      semanticSearchPlaceholder: '意味でスキルを検索...',
      switchToSemantic: 'セマンティック検索に切り替え',
      switchToLocal: 'ローカル検索に切り替え',
    },

    search: {
      searchApps: '検索アプリ',
      createSearch: '検索を作成',
      searchGreeting: '本日はどのようなご用件でしょうか？',
      profile: 'プロフィールを非表示',
      locale: 'ロケール',
      embedCode: '埋め込みコード',
      id: 'ID',
      copySuccess: 'コピーしました',
      welcomeBack: 'おかえりなさい',
      searchSettings: '検索設定',
      name: '名前',
      nameRequired: '名前は必須です',
      avatar: 'アバター',
      description: '説明',
      datasets: 'データセット',
      datasetRequired: 'データセットが少なくとも1つ必要です',
      rerankModel: '再ランクモデル',
      rerankModelRequired:
        'リランキングが有効な場合、リランキングモデルは必須です',
      AISummary: 'AI要約',
      modelRequired:
        'AI要約、関連検索、クエリマインドマップが有効な場合、モデルは必須です',
      enableWebSearch: 'Web検索を有効にする',
      enableRelatedSearch: '関連検索を有効にする',
      showQueryMindmap: 'クエリのマインドマップを表示',
      embedApp: 'アプリを埋め込む',
      relatedSearch: '関連検索',
      descriptionValue: 'あなたは有能なアシスタントです。',
      okText: '保存',
      cancelText: 'キャンセル',
      chooseDataset: '先にデータセットを選択してください',
      selectLocalePlaceholder: 'ロケールを選択してください',
    },

    dataflowParser: {
      result: '結果',
      parseSummary: '解析サマリー',
      parseSummaryTip: 'パーサー：DeepDoc',
      parserMethod: 'パーサー方式',
      outputFormat: '出力形式',
      rerunFromCurrentStep: '現在のステップから再実行',
      rerunFromCurrentStepTip:
        '変更が検出されました。クリックして再実行してください。',
      confirmRerun: '再実行プロセスの確認',
      confirmRerunModalContent:
        '\n      <p class="text-sm text-text-disabled font-medium mb-2">\n        <span class="text-text-secondary">{{step}}</span> ステップから処理を再実行しようとしています。\n      </p>\n      <p class="text-sm mb-3 text-text-disabled">これにより次が行われます:</p><br />\n      <ul class="list-disc list-inside space-y-1 text-sm text-text-secondary">\n        <li>• 現在のステップ以降の既存の結果を上書きします</li>\n        <li>• 追跡用の新しいログエントリを作成します</li>\n        <li>• それより前のステップは変更されません</li>\n      </ul>',
      changeStepModalTitle: 'ステップ切り替えの警告',
      changeStepModalContent:
        '\n      <p>現在、このステージの結果を編集しています。</p>\n      <p>後のステージに切り替えると、変更内容は失われます。</p>\n      <p>変更を保持するには、「再実行」をクリックして現在のステージを再実行してください。</p> ',
      changeStepModalConfirmText: '切り替える',
      changeStepModalCancelText: 'キャンセル',
      unlinkPipelineModalTitle: '取り込みパイプラインの連携を解除',
      unlinkPipelineModalConfirmText: '連携解除',
      unlinkPipelineModalContent:
        '\n      <p>連携を解除すると、このデータセットは現在の取り込みパイプラインと接続されなくなります。</p>\n      <p>すでに解析中のファイルは、完了するまで処理が続行されます</p>\n      <p>まだ解析されていないファイルは、以降処理されなくなります</p> <br/>\n      <p>続行してもよろしいですか？</p> ',
      unlinkSourceModalTitle: 'データソースの連携を解除',
      unlinkSourceModalContent:
        '\n      <p>このデータソースの連携を解除してもよろしいですか？</p>',
      unlinkSourceModalConfirmText: '連携解除',
    },

    memories: {
      llmTooltip:
        '会話内容を分析し、重要な情報を抽出して構造化されたメモリーサマリーを生成します。',
      embeddingModelTooltip:
        'テキストを数値ベクトルに変換し、意味的な類似検索とメモリー検索に使用します。',
      embeddingModelError:
        'メモリータイプは必須であり、「生データ」タイプは削除できません。',
      memoryTypeTooltip:
        '生データ: ユーザーとエージェント間の生の対話内容（デフォルトで必須）。\n意味記憶: ユーザーや世界に関する一般的な知識・事実。\nエピソード記憶: 特定の出来事や体験のタイムスタンプ付き記録。\n手続き記憶: 習得したスキル、習慣、自動化された手順。',
      raw: '生データ',
      semantic: '意味記憶',
      episodic: 'エピソード記憶',
      procedural: '手続き記憶',
      editName: '名前を編集',
      memory: 'メモリー',
      createMemory: 'メモリーを作成',
      name: '名前',
      memoryNamePlaceholder: 'メモリー名',
      memoryType: 'メモリータイプ',
      embeddingModel: '埋め込みモデル',
      selectModel: 'モデルを選択',
      llm: 'LLM',
      delMemoryWarn:
        '削除すると、このメモリー内のすべてのメッセージが削除され、エージェントから取得できなくなります。',
    },

    mcp: {
      export: 'エクスポート',
      import: 'インポート',
      url: 'URL',
      serverType: 'サーバータイプ',
      addMCP: 'MCPを追加',
      editMCP: 'MCPを編集',
      toolsAvailable: '個の利用可能なツール',
      mcpServers: 'MCPサーバー',
      mcpServer: 'MCPサーバー',
      customizeTheListOfMcpServers: 'MCPサーバーの一覧をカスタマイズ',
      cachedTools: '個のキャッシュ済みツール',
      bulkManage: '一括管理',
      exitBulkManage: '一括管理を終了',
      selected: '選択済み',
      noServerSelected: '少なくとも1つのMCPサーバーを選択してください',
    },

    explore: {
      title: '起動',
      sessions: 'セッション',
      newSession: '新しいセッション',
      newSessionLabel: '新しい会話を開始',
      deleteSession: 'セッションを削除',
      searchSessions: 'セッションを検索...',
      noSessionSelected: 'セッションを選択するか、新規作成してください',
      noSessionsFound: 'セッションが見つかりません',
      createFirstSession: '最初のセッションを作成',
      deleteSelectedConfirm:
        '{{count}} 件のセッションを削除してもよろしいですか？',
      batchDeleteSessions: 'セッションを削除',
    },

    empty: {
      noMCP: '利用可能なMCPサーバーがありません',
      agentTitle: 'まだエージェントアプリが作成されていません',
      notFoundAgent: 'エージェントアプリが見つかりません',
      datasetTitle: 'まだデータセットが作成されていません',
      notFoundDataset: 'データセットが見つかりません',
      chatTitle: 'まだチャットアプリが作成されていません',
      notFoundChat: 'チャットアプリが見つかりません',
      searchTitle: 'まだ検索アプリが作成されていません',
      notFoundSearch: '検索アプリが見つかりません',
      memoryTitle: 'まだメモリーが作成されていません',
      notFoundMemory: 'メモリーが見つかりません',
      skillsTitle: 'まだスキルスペースが作成されていません',
      notFoundSkills: 'スキルスペースが見つかりません',
      addNow: '今すぐ追加',
    },

    datasetOverview: {
      downloadTip: 'データソースからダウンロード中のファイルです。',
      processingTip: '取り込みパイプラインで処理中のファイルです。',
      totalFiles: '合計ファイル数',
      downloading: 'ダウンロード中',
      downloadSuccessTip: 'ダウンロード成功件数',
      downloadFailedTip: 'ダウンロード失敗件数',
      processingSuccessTip: '処理成功件数',
      processingFailedTip: '処理失敗件数',
      processing: '処理中',
      noData: 'ログはまだありません',
    },

    deleteModal: {
      delAgent: 'エージェントを削除',
      delDataset: 'データセットを削除',
      delSearch: '検索を削除',
      delFile: 'ファイルを削除',
      delFiles: 'ファイルを削除',
      delFilesContent: '{{count}} 件のファイルを選択中',
      delChat: 'チャットを削除',
      delMember: 'メンバーを削除',
      delMemory: 'メモリーを削除',
    },

    knowledgeCompilation: {
      addTemplateGroup: 'テンプレートグループを追加',
      addTemplateGroupDescription:
        'テンプレートを設定して保存すると、コンパイルテンプレートグループが作成されます。',
      editTemplateGroup: 'テンプレートグループを編集',
      deleteTemplateGroupTitle: 'テンプレートグループを削除',
      deleteTemplateGroupDescription:
        'このテンプレートグループを削除してもよろしいですか？この操作は元に戻せません。',
      templateNameRequired: 'テンプレート名を入力してください',
      templateKindRequired: '種類を選択してください',
      builtinTemplates: '組み込みテンプレート',
      entitySpecification: 'エンティティ仕様',
      relationSpecification: 'リレーション仕様',
      conceptSpecification: 'コンセプト仕様',
      claimSpecification: 'クレーム仕様',
      fieldType: 'タイプ',
      fieldTypeRequired: 'タイプを選択してください',
      description: '説明',
      fieldDescriptionRequired: '説明を入力してください',
      fieldRule: 'ルール',
      addField: 'フィールドを追加',
      editField: 'フィールドを編集',
      selectFieldType: 'フィールドタイプを選択',
      fieldTypeExists: 'このフィールドタイプは既に存在します',
      example: '例',
      instruction: '指示',
      custom: 'カスタム',
      blueprints: 'ブループリント',
      globalRules: 'グローバルルール',
      globalRulesPlaceholder: 'グローバルなコンパイルルールを入力してください',
      wikiMode: 'Wikiモード',
      entityMode: 'エンティティモード',
      topicMode: 'トピックモード',
      wikiModeRequired: 'Wikiモードを選択してください',
      wikiModeTip:
        'エンティティモード：エンティティまたは概念ごとにWikiページを1つ作成します。トピックモード：関連するエンティティや概念をLLMがトピックごとに同じWikiページへまとめます。',
      raptorTreeSettings: 'RAPTORツリー設定',
      summarizationPrompt: '要約プロンプト',
      claimExtractionPrompt: '主張抽出プロンプト',
      claimExtractionPromptTip:
        'クラスタリングの前に、リーフチャンクから逐語的な証拠付きの原子的な主張を収集するためのシステムプロンプト。空欄の場合は組み込みの仕様を使用します。',
      maxToken: '最大トークン数',
      maxTokenRequired: '最大トークン数を入力してください',
      clusteringThreshold: 'クラスタリング閾値',
      clusteringThresholdTip:
        '隣接チャンクの類似度でクラスタを分割する際のパーセンタイルを設定します。値が大きいほどクラスタの境界が増えます。',
      clusteringRatio: 'クラスタリング比率',
      clusteringRatioTip:
        '入力チャンクに対するクラスタ数の上限を割合で設定します。値が小さいほどクラスタ数は少なくなります。',
      rechunkByTreeLeaves: 'ツリーの葉ノードで再チャンク化',
      rechunkByTreeLeavesTip:
        '各葉クラスターの元チャンクを1つの置換用チャンクに統合します。元のチャンクは保持されますが、検索には使用できないマークが付けられます。この設定を有効にできるツリーテンプレートは、グループごとに1つのみです。',
      rechunkInput: 'パーサー出力を再チャンク',
      rechunkInputTip:
        '知識コンパイルタスクに基づいて、LLMにチャンク境界を決めさせます。',
      rechunkRules: '再チャンクのルール',
      rechunkRulesPlaceholder:
        'このコンパイルタスクで、LLMがソースチャンクをどのようにグループ化すべきかを記述してください。',
      configuration: '設定',
      jsonPreview: 'JSONプレビュー',
      processFlow: '処理フロー',
      processFlowComingSoon: '処理フローのプレビューは近日公開予定です',
      compilationTitleSuffix: 'のデータセット',
      artifacts: '成果物',
      llmWiki: 'LLM Wiki',
      skills: 'スキル',
      navTree: 'ツリー／PageIndex',
      graph: 'グラフ',
      structureMindmap: 'マインドマップ',
      noWikiPages: 'wikiページはまだありません',
      noSkills: 'スキルはまだありません',
      noStructureGraph: 'グラフはまだありません',
      noStructureMindmap: 'マインドマップはまだありません',
      contents: 'ナビゲーション',
      topics: 'トピック',
      searchEntity: 'エンティティを検索',
      graphEntityCount: '{{returned}} / {{total}} エンティティ',
      expandGraph: 'グラフを展開',
      minimizeGraph: 'グラフを最小化',
      graphLegend: 'グラフの凡例',
      graphNodeCount: '{{count}} {{type}}',
      graphLinkCount_one: '{{count}} リンク',
      graphLinkCount_other: '{{count}} リンク',
      graphNodeTypes: {
        entity_one: 'エンティティ',
        entity_other: 'エンティティ',
        concept_one: 'コンセプト',
        concept_other: 'コンセプト',
        topic_one: 'トピック',
        topic_other: 'トピック',
        other_one: 'その他',
        other_other: 'その他',
      },
      selectArtifact: 'ナビゲーションから項目を選択すると詳細が表示されます',
      sourceDocuments: 'ソースドキュメント',
      clearWikiTitle: 'wikiをクリア',
      clearWikiDescription:
        'このデータセット内のすべてのwikiページをクリアしてもよろしいですか？この操作は元に戻せません。',
      update: '更新',
      updateTooltip:
        '{{newlyUploaded}} 件の新規、{{removed}} 件の削除、{{changed}} 件の変更ドキュメントが見つかりました。クリックするとコンパイルして現在のWikiにマージします。',
      updateSheetTitle: 'Wikiを更新',
      updateStructureSheetTitle: '{{name}} を更新',
      updateStructureTooltip:
        '{{newlyUploaded}} 件の新規、{{removed}} 件の削除ドキュメントが見つかりました。クリックすると {{name}} を更新します。',
      generate: '生成',
      compiling: 'コンパイル中…',
      compilingCounts: '{{inflight}} 件を処理中 / {{backlog}} 件がキュー待ち',
      autoCompiled: 'ドキュメントの解析時に自動でコンパイルされます。',
      export: 'エクスポート',
      version: 'バージョン',
      versionHistory: 'バージョン履歴',
      versionDiff: 'このバージョンでの変更点',
      noDiffAvailable: '表示する変更はありません',
      commit: 'コミット',
      confirmCommit: 'コミットを確定',
      versionContent: 'バージョン内容',
      versionContentPlaceholder: 'バージョン内容を入力してください',
      versionContentRequired: 'バージョン内容を入力してください',
      viewUpdateLogs: '更新ログを表示',
      log: 'ログ',
      createDirectoryFolder: 'ディレクトリを作成',
      directoryRule: 'ルール',
      deleteStructureConfirm: '{{name}} を削除してもよろしいですか？',
      skillFolders: 'スキル',
      skillEmpty: '利用可能なスキルがありません',
      skillDeleteAllTitle: 'すべてのスキルを削除',
      skillDeleteAllDescription:
        'すべてのスキルを削除してもよろしいですか？この操作は取り消せません。',
      skillDeleteTitle: 'スキルを削除',
      skillDeleteDescription: 'このスキルを削除してもよろしいですか？',
      navTitle: 'ナビゲーションツリー',
      navLogTitle: 'ナビゲーションツリーのログ',
      navEmpty: 'ナビゲーションノードがありません',
      navLoadFailed: 'ナビゲーションツリーを読み込めませんでした',
      navChildLoadFailed: '子ノードを読み込めませんでした',
      navLoading: '読み込み中...',
      navSelectNode: '詳細を表示するには子ノードを選択してください',
      navNoDescription: '説明がありません',
      navKeywords: 'キーワード',
      navEntities: 'エンティティ',
      navGraphContent: 'グラフ全体のコンテンツ',
      navDocCount: '{{count}} 件のドキュメント',
      navDeleteAllTitle: 'ナビゲーションツリーを削除',
      navDeleteAllDescription:
        'ナビゲーションツリー全体を削除してもよろしいですか？この操作は取り消せません。',
      navDeleteNodeTitle: 'ノードを削除',
      navDeleteNodeDescription:
        'このノードとその子ノードを削除してもよろしいですか？',
      representationEmpty:
        'パイプラインのコンパイラが設定されていないか、アーティファクトが抽出されていません。',
      representationUnsupported: 'この表現形式にはまだ対応していません。',
      claimsPanelTitle: 'アサーション · {{name}}',
      claimsTotal: '全 {{count}} 件',
      claimsLoading: 'アサーションを読み込み中…',
      claimsEmpty: 'このクラスターからアサーションは抽出されませんでした。',
      claimsLoadMore: 'さらに読み込む（残り {{remaining}} 件）',
      claimsMoreEvidence: '他に {{count}} 件の証拠',
      claimsCollapseEvidence: '折りたたむ',
      claimsNodeDetail: '詳細',
    },

    llmTools: {
      bad_calculator: {
        name: '電卓',
        description:
          '2つの数値の合計を計算するツールです（誤った答えを返します）',

        params: {
          a: '1つ目の数値',
          b: '2つ目の数値',
        },
      },
    },

    modal: {
      okText: '確認',
      cancelText: 'キャンセル',
    },

    pagination: {
      total: '合計 {{total}} 件',
      page: '{{page}} 件 / ページ',
    },
  },
};
