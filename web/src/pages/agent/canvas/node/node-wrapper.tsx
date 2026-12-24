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

import { cn } from '@/lib/utils';
import { Loader } from 'lucide-react';
import { HTMLAttributes, useContext } from 'react';
import { AgentInstanceContext } from '../../context';

type IProps = HTMLAttributes<HTMLDivElement> & { selected?: boolean };

export function NodeWrapper({ children, className, selected, id }: IProps) {
  const { currentSendLoading, startButNotFinishedNodeIds = [] } =
    useContext(AgentInstanceContext);
  return (
    <section
      className={cn(
        'bg-bg-component p-2.5 rounded-4xl w-[200px] border border-border-button text-xs group hover:shadow-md',
        { 'border border-accent-primary': selected },
        className,
      )}
    >
      {id &&
        startButNotFinishedNodeIds.indexOf(id as string) > -1 &&
        currentSendLoading && (
          <div className=" absolute right-0 left-0 top-0 flex items-start justify-end p-2">
            <Loader size={12} className=" animate-spin" />
          </div>
        )}
      {children}
    </section>
  );
}
