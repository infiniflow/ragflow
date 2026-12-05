import { ContainerSheet } from '@/components/container-sheet';
import { ProcessLogContent, type ILogInfo } from './process-log-modal';

type ProcessLogSheetProps = {
  open: boolean;
  onClose: () => void;
  container: HTMLElement;
  title: string;
  logInfo: ILogInfo;
  translateKey?: string;
  datasetId?: string;
  logId?: string;
};

export function ProcessLogSheet({
  open,
  onClose,
  container,
  title,
  logInfo,
  translateKey,
  datasetId,
  logId,
}: ProcessLogSheetProps) {
  return (
    <ContainerSheet
      open={open}
      onClose={onClose}
      container={container}
      title={title}
    >
      <ProcessLogContent
        visible={open}
        logInfo={logInfo}
        translateKey={translateKey}
        datasetId={datasetId}
        logId={logId}
      />
    </ContainerSheet>
  );
}
