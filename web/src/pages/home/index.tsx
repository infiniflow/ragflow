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

import { PageFrame } from '@/components/page-frame';
import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { NextBanner } from './banner';
import { Recents } from './recents';
import { Templates } from './templates';

const Home = () => {
  return (
    <div className="h-full pt-2.5">
      <PageFrame className="overflow-y-auto rounded-xl border border-border-default px-5 py-3">
        <article className="w-full space-y-10 pb-8">
          <NextBanner />
          <Recents />
          {!IS_DESKTOP_BUILD && <Templates />}
        </article>
      </PageFrame>
    </div>
  );
};

export default Home;
