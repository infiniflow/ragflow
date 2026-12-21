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

import { ParseType } from '@/constants/knowledge';
import { buildFormSchema } from './form-schema';

jest.mock('@/components/compilation-template-form-field', () => ({}));

const BaseValues = {
  name: 'kb',
  embedding_model: 'text-embedding',
  pagerank: 0,
};

function missingIssuePaths(result: {
  success: boolean;
  error?: { issues: { path: (string | number)[] }[] };
}) {
  return (result.error?.issues ?? []).map((issue) => issue.path.join('.'));
}

describe('buildFormSchema parser-option-missing rule', () => {
  it('rejects a missing pipeline selection on the pipeline_id field', () => {
    const schema = buildFormSchema(true);
    const result = schema.safeParse({
      ...BaseValues,
      parse_type: ParseType.Pipeline,
      pipeline_id: 'deleted-pipeline',
      pipeline_version_id: 'v1',
    });

    expect(result.success).toBe(false);
    expect(missingIssuePaths(result)).toContain('pipeline_id');
  });

  it('rejects a missing builtin selection on the parser_id field', () => {
    const schema = buildFormSchema(true);
    const result = schema.safeParse({
      ...BaseValues,
      parse_type: ParseType.BuiltIn,
      parser_id: 'deleted-parser',
    });

    expect(result.success).toBe(false);
    expect(missingIssuePaths(result)).toContain('parser_id');
  });

  it('passes when the selected option still exists', () => {
    const schema = buildFormSchema(false);
    const result = schema.safeParse({
      ...BaseValues,
      parse_type: ParseType.BuiltIn,
      parser_id: 'general',
    });

    expect(result.success).toBe(true);
  });
});
