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

export interface UserResourceUsage {
  name: string;
  count: number;
  bytes: number;
}

export interface UserResourceTotals {
  count: number;
  bytes: number;
  resources: UserResourceUsage[] | null;
  resource_count: number;
}

export interface UserDeletionScan {
  id: string;
  name: string;
  email: string;
  last_login_time: string | null;
  sql: UserResourceTotals;
  s3: UserResourceTotals;
  es: UserResourceTotals;
  engine: string;
  retained_sql_bytes: number;
}
