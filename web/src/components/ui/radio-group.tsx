'use client';

import * as RadioGroupPrimitive from '@radix-ui/react-radio-group';
import { CircleIcon } from 'lucide-react';
import * as React from 'react';

import { cn } from '@/lib/utils';
import { persianDirection } from '@/utils/persian-direction';
import { useTranslation } from 'react-i18next';

const RadioGroup = React.forwardRef<
  React.ElementRef<typeof RadioGroupPrimitive.Root>,
  React.ComponentProps<typeof RadioGroupPrimitive.Root>
>(({ className, dir, ...props }, ref) => {
  const { i18n } = useTranslation();
  return (
    <RadioGroupPrimitive.Root
      ref={ref}
      data-slot="radio-group"
      dir={dir ?? persianDirection(i18n?.resolvedLanguage ?? i18n?.language)}
      className={cn('grid gap-3', className)}
      {...props}
    />
  );
});

RadioGroup.displayName = 'RadioGroup';

const RadioGroupItem = React.forwardRef<
  React.ElementRef<typeof RadioGroupPrimitive.Item>,
  React.ComponentProps<typeof RadioGroupPrimitive.Item>
>(({ className, ...props }, ref) => {
  return (
    <RadioGroupPrimitive.Item
      ref={ref}
      data-slot="radio-group-item"
      className={cn(
        'text-primary aspect-square size-4 shrink-0 rounded-full',
        'transition-all outline-none border border-border-button bg-bg-component',
        'hover:border-border-default hover:bg-border-default',
        'focus-visible:border-border-default focus-visible:bg-border-default',
        'aria-[invalid=true]:border-state-error aria-[invalid=true]:bg-state-error/5 aria-[invalid=true]:text-state-error',
        'disabled:cursor-not-allowed disabled:opacity-50',
        className,
      )}
      {...props}
    >
      <RadioGroupPrimitive.Indicator
        data-slot="radio-group-indicator"
        className="relative flex items-center justify-center"
      >
        <CircleIcon className="fill-current absolute top-1/2 left-1/2 size-2 -translate-x-1/2 -translate-y-1/2" />
      </RadioGroupPrimitive.Indicator>
    </RadioGroupPrimitive.Item>
  );
});

RadioGroupItem.displayName = 'RadioGroupItem';

export { RadioGroup, RadioGroupItem };
