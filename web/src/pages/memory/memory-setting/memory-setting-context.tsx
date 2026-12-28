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

import { IMemory } from '@/pages/memories/interface';
import React, { createContext, ReactNode, useContext } from 'react';

interface MemorySettingContextType {
  data: IMemory;
}

const MemorySettingContext = createContext<
  MemorySettingContextType | undefined
>(undefined);

export const MemorySettingProvider: React.FC<{
  children: ReactNode;
  data: IMemory;
}> = ({ children, data }) => {
  return (
    <MemorySettingContext.Provider value={{ data }}>
      {children}
    </MemorySettingContext.Provider>
  );
};

// oxlint-disable-next-line react-refresh/only-export-components
export const useMemorySettingContext = (): MemorySettingContextType => {
  const context = useContext(MemorySettingContext);
  if (context === undefined) {
    throw new Error(
      'useMemorySettingContext must be used within a MemorySettingProvider',
    );
  }
  return context;
};
