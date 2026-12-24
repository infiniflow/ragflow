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

import {
  AssertionReviewAction,
  AssertionReviewStatus,
} from '@/interfaces/database/ontology-model';

/**
 * How much of the review queue to read.
 *
 * `dataset_ids` is a comma-joined list rather than an array because the queue is
 * read with a GET, and it is optional: a model is one template over many
 * datasets, so "the queue" means all of them unless the reader says otherwise.
 */
export interface IAssertionReviewRequestParams {
  status?: AssertionReviewStatus;
  class?: string;
  property?: string;
  source_type?: string;
  target_type?: string;
  /**
   * Contract fields the row must be missing at least one of, comma-joined.
   *
   * Server-side on purpose: "missing a contract field" is a filter, not a sort —
   * filtering the page that happens to be loaded would answer a question about
   * the corpus with an answer about the window.
   */
  missing?: string;
  dataset_ids?: string;
  limit?: number;
  offset?: number;
}

/**
 * One verdict in a batch.
 *
 * `dataset_id` travels with the id because an assertion id is only unique
 * inside its dataset — the same row name can be compiled into several.
 */
export interface IAssertionReviewRequestBody {
  items: {
    id: string;
    dataset_id: string;
    action: AssertionReviewAction;
    note?: string;
  }[];
}
