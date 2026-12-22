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

import zhTraditional from '../zh-traditional';

type LocaleCase = {
  path: string;
  expected?: string;
  required?: string[];
  forbidden?: RegExp;
};

const cases: LocaleCase[] = [
  { path: 'common.save', expected: '儲存' },
  { path: 'knowledgeConfiguration.save', expected: '儲存' },
  {
    path: 'knowledgeDetails.delimiterTip',
    required: ['建議文本塊大小', '設置文本分段標識符'],
    forbidden: /建议|文本块|设置/,
  },
  {
    path: 'knowledgeConfiguration.table',
    required: [
      '對於',
      '必須',
      '我們',
      '能夠',
      '列舉',
      '同義詞',
      '斜槓',
      '方括號',
      '枚舉',
      '供應商',
      '顏色',
      '黃色',
      '紅色',
      '尺碼',
      '學歷',
      '職高',
      '碩士',
      '中專',
      '專科',
      '專升本',
      '都將被視為一個塊',
      '列標題',
      '術語',
      '有意義',
    ],
    forbidden:
      /对于|必须|我们|能够|列举|同义词|斜杠|方括号|枚举|供应商|颜色|黄色|红色|尺码|学历|职高|硕士|中专|专科|专升本|都将被视为|标题|术语|有意义/,
  },
  {
    path: 'knowledgeConfiguration.promptText',
    expected:
      '請總結以下段落。 小心數字，不要編造。 段落如下：\n      {cluster_content}\n以上就是你需要總結的內容。',
    forbidden: /请請/,
  },
  { path: 'chunk.delete', expected: '刪除' },
  { path: 'chat.emptyResponse', expected: '空回覆' },
  { path: 'chat.system', expected: '系統提示詞' },
  {
    path: 'chat.thinkingTip',
    required: ['官方模型供應商'],
    forbidden: /供应商/,
  },
  { path: 'setting.avatar', expected: '頭像' },
  { path: 'setting.model', expected: '模型供應商' },
  {
    path: 'setting.baseUrlTip',
    required: ['中間供應商'],
    forbidden: /供应商/,
  },
  {
    path: 'setting.ttsModelTip',
    required: ['如未顯示可選模型', '模型供應商', '是否提供該模型'],
    forbidden: /显示|模型供应商|是否提供该模型/,
  },
  { path: 'setting.secretKeyMessage', expected: '請輸入私鑰' },
  { path: 'setting.publicKeyMessage', expected: '請輸入公鑰' },
  {
    path: 'flow.stringTransformDescription',
    expected: '修改文本內容，目前支援文本分割、文本拼接操作',
  },
  {
    path: 'flow.wenCaiDescription',
    required: ['金融領域的資訊'],
    forbidden: /o息/,
  },
  { path: 'search.searchGreeting', expected: '今天我能為你做些什麼？' },
  {
    path: 'admin.sandboxSettingsPage.description',
    required: ['程式碼執行沙箱供應商'],
    forbidden: /供应商/,
  },
  {
    path: 'admin.sandboxSettingsPage.providerSelection',
    expected: '供應商選擇',
  },
  {
    path: 'admin.sandboxSettingsPage.providerSelectionDescription',
    expected: '為程式碼執行選擇沙箱供應商',
  },
  {
    path: 'admin.sandboxSettingsPage.testConnectionResultModal.testing',
    expected: '正在測試與沙箱供應商的連線...',
  },
  {
    path: 'admin.sandboxSettingsPage.testConnectionResultModal.success',
    expected: '已成功連線沙箱供應商',
  },
  {
    path: 'admin.sandboxSettingsPage.testConnectionResultModal.failed',
    expected: '連線沙箱供應商失敗',
  },
];

const readString = (path: string): string => {
  const value = path
    .split('.')
    .reduce<unknown>(
      (current, key) => (current as Record<string, unknown> | undefined)?.[key],
      zhTraditional.translation,
    );
  if (typeof value !== 'string') {
    throw new Error(`Missing zh-traditional string at ${path}`);
  }
  return value;
};

describe('zh-traditional locale', () => {
  it.each(cases)('$path uses Traditional Chinese', (testCase) => {
    const value = readString(testCase.path);
    if (testCase.expected !== undefined) {
      expect(value).toBe(testCase.expected);
    }
    for (const text of testCase.required ?? []) {
      expect(value).toContain(text);
    }
    if (testCase.forbidden) {
      expect(value).not.toMatch(testCase.forbidden);
    }
  });
});
