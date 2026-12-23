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

// src/components/ui/space.tsx
import React from 'react';

type Direction = 'horizontal' | 'vertical';
type Size = 'small' | 'middle' | 'large';

interface SpaceProps {
  direction?: Direction;
  size?: Size;
  align?: string;
  justify?: string;
  wrap?: boolean;
  className?: string;
  children: React.ReactNode;
}

const sizeClasses: Record<Size, string> = {
  small: 'gap-2',
  middle: 'gap-4',
  large: 'gap-8',
};

const directionClasses: Record<Direction, string> = {
  horizontal: 'flex-row',
  vertical: 'flex-col',
};

const Space: React.FC<SpaceProps> = ({
  direction = 'horizontal',
  size = 'middle',
  align,
  justify,
  wrap = false,
  className = '',
  children,
}) => {
  const baseClasses = 'flex';
  const directionClass = directionClasses[direction];
  const sizeClass = sizeClasses[size];
  const alignClass = align ? `items-${align}` : '';
  const justifyClass = justify ? `justify-${justify}` : '';
  const wrapClass = wrap ? 'flex-wrap' : '';

  const classes = [
    baseClasses,
    directionClass,
    sizeClass,
    alignClass,
    justifyClass,
    wrapClass,
    className,
  ].join(' ');

  return <div className={classes}>{children}</div>;
};

export default Space;
