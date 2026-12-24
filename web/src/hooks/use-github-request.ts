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

import { useQuery } from '@tanstack/react-query';

const GitHubRepositoryApiUrl =
  'https://api.github.com/repos/infiniflow/ragflow';
const GitHubStarsStaleTime = 30 * 60 * 1000;

const GitHubKeys = {
  repositoryStars: () => ['sidebar', 'github-stars'] as const,
};

async function fetchGitHubStars() {
  const response = await fetch(GitHubRepositoryApiUrl);
  if (!response.ok) {
    throw new Error(`GitHub returned ${response.status}`);
  }

  const payload: unknown = await response.json();
  const stars = (payload as { stargazers_count?: unknown } | null)
    ?.stargazers_count;
  if (typeof stars !== 'number') {
    throw new Error('GitHub star count is missing');
  }

  return stars;
}

export function useGitHubStars() {
  return useQuery({
    queryKey: GitHubKeys.repositoryStars(),
    queryFn: fetchGitHubStars,
    staleTime: GitHubStarsStaleTime,
    retry: false,
  });
}
