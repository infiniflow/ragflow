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
  createContext,
  ReactNode,
  useCallback,
  useContext,
  useRef,
} from 'react';

interface DropdownContextType {
  canShowDropdown: () => boolean;
  setActiveDropdown: (type: 'handle' | 'drag') => void;
  clearActiveDropdown: () => void;
}

const DropdownContext = createContext<DropdownContextType | null>(null);

export const useDropdownManager = () => {
  const context = useContext(DropdownContext);
  if (!context) {
    throw new Error('useDropdownManager must be used within DropdownProvider');
  }
  return context;
};

interface DropdownProviderProps {
  children: ReactNode;
}

export const DropdownProvider = ({ children }: DropdownProviderProps) => {
  const activeDropdownRef = useRef<'handle' | 'drag' | null>(null);

  const canShowDropdown = useCallback(() => {
    const current = activeDropdownRef.current;
    return !current;
  }, []);

  const setActiveDropdown = useCallback((type: 'handle' | 'drag') => {
    activeDropdownRef.current = type;
  }, []);

  const clearActiveDropdown = useCallback(() => {
    activeDropdownRef.current = null;
  }, []);

  const value: DropdownContextType = {
    canShowDropdown,
    setActiveDropdown,
    clearActiveDropdown,
  };

  return (
    <DropdownContext.Provider value={value}>
      {children}
    </DropdownContext.Provider>
  );
};
