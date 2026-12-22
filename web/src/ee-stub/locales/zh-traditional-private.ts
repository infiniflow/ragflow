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

/**
 * Enterprise customization overlay for `zh-traditional.ts`.
 *
 * Upstream ships this file as an empty object; the enterprise repository
 * fills the same-path file with real translations, so the shared locale
 * files stay merge conflict-free.
 *
 * Values here are deep-merged over `zh-traditional.ts` (lodash/merge): a key present
 * here overrides the same key in `zh-traditional.ts`.
 */
export default {};
