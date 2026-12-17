import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import { ArrowDown } from 'lucide-react';
import { memo } from 'react';
import { useTranslation } from 'react-i18next';

interface ScrollToBottomButtonProps {
  visible: boolean;
  isStreaming: boolean;
  onClick: () => void;
}

export const ScrollToBottomButton = memo(function ScrollToBottomButton({
  visible,
  isStreaming,
  onClick,
}: ScrollToBottomButtonProps) {
  const { t } = useTranslation();

  return (
    <div
      className={cn(
        'pointer-events-none flex justify-center transition-all duration-200 ease-chat-smooth motion-reduce:transition-none',
        visible
          ? 'translate-y-0 scale-100 opacity-100'
          : 'translate-y-2 scale-95 opacity-0',
      )}
      aria-hidden={!visible}
    >
      <Button
        type="button"
        variant="outline"
        size="sm"
        tabIndex={visible ? 0 : -1}
        onClick={onClick}
        data-testid="chat-scroll-to-bottom"
        className={cn(
          'pointer-events-auto h-8 gap-1.5 rounded-full border-border-default bg-bg-card/95 px-3 text-xs text-text-secondary shadow-md backdrop-blur-md transition-colors hover:border-border-accent hover:text-text-primary',
          !visible && 'pointer-events-none',
        )}
      >
        {isStreaming && (
          <span
            className="size-1.5 rounded-full bg-accent-primary motion-safe:animate-pulse"
            aria-hidden="true"
          />
        )}
        <span>
          {t(isStreaming ? 'chat.turn.generating' : 'chat.turn.scrollToBottom')}
        </span>
        <ArrowDown className="size-3.5" />
      </Button>
    </div>
  );
});
