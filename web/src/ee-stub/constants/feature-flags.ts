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
 * Enterprise seam for capability flags that shared pages read at build time.
 *
 * Open source ships the value used by the public build; the enterprise tree
 * replaces this file and turns the capability off.
 */

/**
 * Whether resources (agents, datasets, memories) expose a `permission` field
 * for choosing between private and team ownership.
 */
export const showPermissionField = true;

/**
 * Whether graph artifacts support editing interactions: relation clicks filter
 * chunks and entities without chunk lineage clear the chunk filter.
 */
export const graphEditEnabled = false;

/**
 * Whether the artifacts page opens the first view with compiled data instead of
 * always defaulting to the wiki view.
 */
export const autoSelectFirstAvailableView = false;
