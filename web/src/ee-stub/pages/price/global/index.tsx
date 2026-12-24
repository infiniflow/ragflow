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

import { ReactNode, createContext, useContext } from 'react';

/**
 * Enterprise seam for the global upgrade modal. The enterprise build replaces
 * this file with the price modal providers; open source never enables billing,
 * so the provider renders its children unchanged.
 */

interface UpgradeModalContextType {
  isModalOpen: boolean;
  openModal: (modalType?: string, modalProps?: any) => void;
  closeModal: () => void;
}

const UpgradeModalContext = createContext<UpgradeModalContextType | undefined>(
  undefined,
);

export const UpgradeModalProvider = ({
  children,
}: {
  children?: ReactNode;
}) => <>{children}</>;

export const useUpgradeModal = () => {
  const context = useContext(UpgradeModalContext);
  return (
    context ?? {
      isModalOpen: false,
      openModal: () => {},
      closeModal: () => {},
    }
  );
};
