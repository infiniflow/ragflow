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
 * Enterprise seam for the navigation helpers used by auth guards and the
 * request interceptors.
 *
 * The enterprise build sends users back to login with a `redirect` query so
 * they land on the page they were viewing. Open source keeps the upstream
 * redirect target and has no post-login redirect hop.
 */

export { redirectToLogin } from '@/utils/authorization-util';

export function redirectToSpecifiedPage(page: string) {
  window.location.href = location.origin + page;
}
