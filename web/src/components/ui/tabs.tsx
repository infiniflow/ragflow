'use client';

import * as TabsPrimitive from '@radix-ui/react-tabs';
import * as React from 'react';
import { useId } from 'react';

import { cn } from '@/lib/utils';
import { persianDirection } from '@/utils/persian-direction';
import { useTranslation } from 'react-i18next';

const Tabs = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.Root>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Root>
>(({ dir, ...props }, ref) => {
  const { i18n } = useTranslation();
  return (
    <TabsPrimitive.Root
      ref={ref}
      {...props}
      dir={dir ?? persianDirection(i18n?.resolvedLanguage ?? i18n?.language)}
    />
  );
});
Tabs.displayName = TabsPrimitive.Root.displayName;

const TabsList = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.List>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.List>
>(({ className, children, style, ...props }, ref) => {
  // Each list gets its own anchor name so multiple TabsLists on the same page
  // do not share a sliding indicator.
  const anchorName = `--tabs-anchor-${useId().replace(/:/g, '')}`;

  return (
    <TabsPrimitive.List
      ref={ref}
      className={cn(
        'relative inline-flex h-10 items-center justify-center rounded-full p-1 bg-bg-card',
        // Tabs share the list width equally so a full-width TabsList reads as an
        // even segmented control instead of clustering on the left.
        '[&>*]:flex-1',
        className,
      )}
      style={{ ...style, '--tabs-anchor': anchorName } as React.CSSProperties}
      {...props}
    >
      {children}
      {/* Sliding indicator. It only resolves an anchor when the browser supports
          CSS anchor positioning; otherwise it stays zero-sized and the active
          trigger keeps its own background (see TabsTrigger). */}
      <span
        aria-hidden="true"
        className={cn(
          'pointer-events-none absolute rounded-full bg-bg-base transition-all',
          '[position-anchor:var(--tabs-anchor)]',
          '[left:anchor(left)] [top:anchor(top)]',
          '[width:anchor-size(width)] [height:anchor-size(height)]',
        )}
      />
    </TabsPrimitive.List>
  );
});
TabsList.displayName = TabsPrimitive.List.displayName;

const TabsTrigger = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.Trigger>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Trigger>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.Trigger
    ref={ref}
    className={cn(
      'relative z-10 inline-flex items-center justify-center whitespace-nowrap rounded-full px-3 py-1.5',
      'text-sm font-medium text-text-secondary ring-offset-background transition-all',
      'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2',
      'disabled:pointer-events-none disabled:opacity-50',
      'data-[state=active]:bg-bg-base data-[state=active]:text-text-primary data-[state=active]:shadow-sm',
      // Expose the active trigger as the list's anchor so the indicator can slide.
      'data-[state=active]:[anchor-name:var(--tabs-anchor)]',
      // When anchor positioning is available the indicator paints the active tab,
      // so the trigger's own background must step aside or the slide is masked.
      'supports-[position-anchor:--tabs-anchor-support]:data-[state=active]:bg-transparent',
      'supports-[position-anchor:--tabs-anchor-support]:data-[state=active]:shadow-none',
      className,
    )}
    {...props}
  />
));
TabsTrigger.displayName = TabsPrimitive.Trigger.displayName;

const TabsContent = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Content>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.Content
    ref={ref}
    className={cn(
      'mt-2 ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2',
      className,
    )}
    {...props}
  />
));
TabsContent.displayName = TabsPrimitive.Content.displayName;

export { Tabs, TabsContent, TabsList, TabsTrigger };
