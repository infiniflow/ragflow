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
 * Build/runtime target. Vite injects __DESKTOP_TARGET__ for both desktop builds
 * and desktop dev sessions so runtime flags stay in sync with the route alias.
 * Jest leaves it undefined and falls back to the Vite mode.
 */
export const IS_DESKTOP_BUILD =
  typeof __DESKTOP_TARGET__ !== 'undefined'
    ? __DESKTOP_TARGET__
    : import.meta.env.MODE === 'desktop';
