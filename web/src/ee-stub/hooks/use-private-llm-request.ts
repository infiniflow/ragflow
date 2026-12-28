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
 * Enterprise seam for the private-LLM admin flags. The enterprise build
 * replaces this file with the private deployment requests; open source is not
 * a private deployment, so the admin flags are off and the default-model
 * action is a no-op. Model providers and the API page are part of the open
 * source product, so their exposure flags stay on.
 */

export const useFetchEnableAdmin = () => ({ data: false, loading: false });

export const useFetchIsAdmin = () => ({ data: false, loading: false });

export const useSetDefaultLlm = () => ({
  data: undefined,
  loading: false,
  setDefaultLlm: async (_params: {
    llm_factory: string;
    llm_name: string;
  }) => {},
});

export const useFetchExposeModelProvider = () => ({
  data: true,
  loading: false,
});

export const useFetchExposeApi = () => ({ data: true, loading: false });
