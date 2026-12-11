import { Modal } from '@/components/ui/modal/modal';
import { IModalProps } from '@/interfaces/common';
import DebugContent from '@/pages/agent/debug-content';
import { buildBeginInputListFromObject } from '@/pages/agent/form/begin-form/utils';
import { BeginQuery } from '@/pages/agent/interface';

interface IProps extends IModalProps<any> {
  ok(parameters: any[]): void;
  data: Record<string, Omit<BeginQuery, 'key'>>;
  /**
   * When set, the close icon, the mask and Escape dismiss the dialog and
   * report the dismissal through hideModal without submitting.
   */
  closable?: boolean;
}
export function ParameterDialog({
  ok,
  data,
  hideModal,
  closable = false,
}: IProps) {
  return (
    <Modal
      open
      title={'Parameter'}
      closable={closable}
      showfooter={false}
      maskClosable={closable}
      onOpenChange={hideModal}
    >
      <div className="mb-8">
        <DebugContent
          parameters={buildBeginInputListFromObject(data)}
          ok={ok}
          isNext={false}
          btnText={'Submit'}
        ></DebugContent>
      </div>
    </Modal>
  );
}
