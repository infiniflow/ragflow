import { IconFontFill } from '@/components/icon-font';
import { cn } from '@/lib/utils';

type NavIconProps = { className?: string };

export function ContextIcon({ className }: NavIconProps) {
  return <IconFontFill name="context" className={className} />;
}

export function ModelIcon({ className }: NavIconProps) {
  return <IconFontFill name="models" className={className} />;
}

export function McpIcon({ className }: NavIconProps) {
  return (
    <IconFontFill
      name="mcp"
      className={cn('origin-center scale-[1.2]', className)}
    />
  );
}
