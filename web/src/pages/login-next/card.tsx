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

import React, { createContext, useEffect, useState } from 'react';
import './index.less';

export const FlipFaceContext = createContext<'front' | 'back'>('front');

type IProps = {
  children: React.ReactNode;
  isLoginPage: boolean;
};
const FlipCard3D = (props: IProps) => {
  const { children, isLoginPage } = props;
  const [isFlipped, setIsFlipped] = useState(false);
  useEffect(() => {
    console.log('title', isLoginPage);
    if (isLoginPage) {
      setIsFlipped(false);
    } else {
      setIsFlipped(true);
    }
  }, [isLoginPage]);
  const isBackfaceVisibilitySupported = () => {
    return (
      CSS.supports('backface-visibility', 'hidden') ||
      CSS.supports('-webkit-backface-visibility', 'hidden') ||
      CSS.supports('-moz-backface-visibility', 'hidden') ||
      CSS.supports('-ms-backface-visibility', 'hidden')
    );
  };
  return (
    <>
      {isBackfaceVisibilitySupported() && (
        <div className="relative w-full h-full perspective-1000">
          <div
            className={`relative w-full h-full transition-transform transform-style-3d ${isFlipped ? 'rotate-y-180' : ''}`}
          >
            {/* Front Face */}
            <div
              className="absolute inset-0 flex items-center justify-center backface-hidden rotate-y-0"
              {...(!isFlipped ? { 'data-testid': 'auth-card-active' } : {})}
            >
              <FlipFaceContext.Provider value="front">
                {children}
              </FlipFaceContext.Provider>
            </div>

            {/* Back Face */}
            <div
              className="absolute inset-0 flex items-center justify-center backface-hidden rotate-y-180"
              {...(isFlipped ? { 'data-testid': 'auth-card-active' } : {})}
            >
              <FlipFaceContext.Provider value="back">
                {children}
              </FlipFaceContext.Provider>
            </div>
          </div>
        </div>
      )}
      {!isBackfaceVisibilitySupported() && (
        <div data-testid="auth-card-active">
          <FlipFaceContext.Provider value={isFlipped ? 'back' : 'front'}>
            {children}
          </FlipFaceContext.Provider>
        </div>
      )}
    </>
  );
};

export default FlipCard3D;
