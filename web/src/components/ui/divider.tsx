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

// src/components/ui/divider.tsx
import React from 'react';

type Direction = 'horizontal' | 'vertical';
type DividerType = 'horizontal' | 'vertical' | 'text';

interface DividerProps {
  direction?: Direction;
  type?: DividerType;
  text?: React.ReactNode;
  color?: string;
  margin?: string;
  className?: string;
}

const Divider: React.FC<DividerProps> = ({
  direction = 'horizontal',
  type = 'horizontal',
  text,
  color = 'border-border-button',
  margin = 'my-4',
  className = '',
}) => {
  const baseClasses = 'flex items-center';
  const directionClass = direction === 'horizontal' ? 'flex-row' : 'flex-col';
  const colorClass = color.startsWith('border-') ? color : `border-${color}`;
  const marginClass = margin || '';
  const textClass = 'px-4 text-sm text-muted-foreground';

  // Default vertical style
  if (direction === 'vertical') {
    return (
      <div
        className={`h-full ${colorClass} border-l ${marginClass} ${className}`}
      >
        {type === 'text' && (
          <div className="transform -rotate-90 px-2 whitespace-nowrap">
            {text}
          </div>
        )}
      </div>
    );
  }

  // Horizontal with text
  if (type === 'text') {
    return (
      <div
        className={`${baseClasses} ${directionClass} ${marginClass} ${className}`}
      >
        <div className={`flex-1 ${colorClass} border-t`}></div>
        <div className={textClass}>{text}</div>
        <div className={`flex-1 ${colorClass} border-t`}></div>
      </div>
    );
  }

  // Default horizontal
  return (
    <div className={`${colorClass} border-t ${marginClass} ${className}`} />
  );
};

export default Divider;
