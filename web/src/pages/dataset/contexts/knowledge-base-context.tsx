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

import { IDataset } from '@/interfaces/database/dataset';
import React, { createContext, ReactNode, useContext } from 'react';

interface KnowledgeBaseContextType {
  knowledgeBase: IDataset | null;
  loading: boolean;
}

const KnowledgeBaseContext = createContext<
  KnowledgeBaseContextType | undefined
>(undefined);

export const KnowledgeBaseProvider: React.FC<{
  children: ReactNode;
  knowledgeBase: IDataset | null;
  loading: boolean;
}> = ({ children, knowledgeBase, loading }) => {
  return (
    <KnowledgeBaseContext.Provider value={{ knowledgeBase, loading }}>
      {children}
    </KnowledgeBaseContext.Provider>
  );
};

// oxlint-disable-next-line react-refresh/only-export-components
export const useKnowledgeBaseContext = (): KnowledgeBaseContextType => {
  const context = useContext(KnowledgeBaseContext);
  if (context === undefined) {
    throw new Error(
      'useKnowledgeBaseContext must be used within a KnowledgeBaseProvider',
    );
  }
  return context;
};

// oxlint-disable-next-line react-refresh/only-export-components
export const useResourceTenantId = (): string | undefined => {
  return useKnowledgeBaseContext().knowledgeBase?.tenant_id;
};
