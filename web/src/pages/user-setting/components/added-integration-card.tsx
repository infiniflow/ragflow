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

import { Button, type ButtonProps } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { cn } from '@/lib/utils';
import { type ReactNode } from 'react';

export type AddedIntegrationItem = {
  id: string;
  name: string;
  subtitle?: ReactNode;
  actions: ReactNode;
};

type AddedIntegrationCardProps = {
  icon: ReactNode;
  name: string;
  items: AddedIntegrationItem[];
};

export const AddedIntegrationCard = ({
  icon,
  name,
  items,
}: AddedIntegrationCardProps) => (
  <Card className="bg-transparent border border-border-button px-5 pt-[10px] pb-5 rounded-3xl">
    <CardHeader className="flex flex-row items-center justify-between space-y-0 p-0 pb-3">
      <CardTitle className="text-base items-center flex gap-1 font-normal">
        {icon}
        {name}
      </CardTitle>
    </CardHeader>
    <CardContent className="p-2 flex flex-col gap-2">
      {items.map((item) => (
        <div
          key={item.id}
          className="flex flex-row items-center justify-between rounded-3xl bg-bg-card px-[10px] py-4"
        >
          <div className="flex flex-col gap-0.5">
            <div className="text-sm text-text-primary">{item.name}</div>
            {item.subtitle}
          </div>
          <div className="text-sm text-text-secondary flex gap-2">
            {item.actions}
          </div>
        </div>
      ))}
    </CardContent>
  </Card>
);

type IntegrationActionButtonProps = Pick<
  ButtonProps,
  'onClick' | 'title' | 'aria-label' | 'className' | 'children'
> & {
  danger?: boolean;
};

export const IntegrationActionButton = ({
  danger,
  className,
  ...props
}: IntegrationActionButtonProps) => (
  <Button
    variant="ghost"
    className={cn(
      'rounded-lg px-2 py-1 bg-transparent',
      danger
        ? 'hover:bg-state-error-5 hover:text-state-error'
        : 'hover:bg-bg-card',
      className,
    )}
    {...props}
  />
);
