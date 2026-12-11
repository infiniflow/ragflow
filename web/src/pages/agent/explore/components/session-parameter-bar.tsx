import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import { BeginQuery } from '@/pages/agent/interface';
import { SlidersHorizontal } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { formatBeginParameterValue } from '../utils/format-begin-parameter';

interface SessionParameterBarProps {
  beginInputs: BeginQuery[];
  // The inputs submitted for the displayed session; read-only once set.
  params: BeginQuery[];
  missing: boolean;
  onFill(): void;
}

export function SessionParameterBar({
  beginInputs,
  params,
  missing,
  onFill,
}: SessionParameterBarProps) {
  const { t } = useTranslation();

  if (missing) {
    const hint = t('explore.beginParametersRequired', {
      count: beginInputs.length,
    });

    return (
      <div
        className="mb-2 flex items-center gap-2 rounded-xl border border-border-button px-3 py-2 text-sm text-text-secondary"
        data-testid="agent-explore-begin-parameters-missing"
      >
        <SlidersHorizontal className="size-4 shrink-0" />
        <TruncatedText
          as="span"
          className="min-w-0 flex-1 truncate"
          tooltip={hint}
        >
          {hint}
        </TruncatedText>
        <Button
          variant="secondary"
          size="sm"
          className="shrink-0"
          onClick={onFill}
        >
          {t('explore.fillBeginParameters')}
        </Button>
      </div>
    );
  }

  return (
    <div
      className="mb-2 flex items-center gap-2 overflow-x-auto text-sm text-text-secondary"
      data-testid="agent-explore-begin-parameters"
    >
      <span className="shrink-0">{t('explore.beginParameters')}</span>
      {params.map((param) => {
        const summary = `${param.name || param.key}: ${formatBeginParameterValue(param)}`;

        return (
          <TruncatedText
            key={param.key}
            as="span"
            className="max-w-64 shrink-0 truncate rounded-md bg-bg-card px-2 py-1 text-text-primary"
            tooltip={summary}
          >
            {summary}
          </TruncatedText>
        );
      })}
    </div>
  );
}
