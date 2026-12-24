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

import { FileType } from '@/constants/file';
import fixture from './image-field-contract.fixture.json';
import { FormSchema } from './schema';
import { normalizeParserFormValues } from './utils';

// Same fixture as the Go contract test. An error case must be rejected by the
// frontend schema just as the backend normalizer rejects it; a valid case must
// normalize to the identical canonical shape.
describe('image field cross-layer contract fixture', () => {
  for (const c of fixture) {
    it(c.name, () => {
      const values = { setups: [{ fileFormat: FileType.Image, ...c.setup }] };
      if (c.wantError) {
        expect(FormSchema.safeParse(values).success).toBe(false);
        return;
      }
      const normalized = normalizeParserFormValues(values);
      expect(normalized.setups[0]).toMatchObject(c.want!);
    });
  }
});
