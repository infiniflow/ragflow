import { ChunkerImageForm as ImageForm } from '@/components/chunker-image-options';
import { useFormContext } from 'react-hook-form';
import { useWatchFormChange } from '../hooks/use-watch-form-change';
import type { INextOperatorForm } from '../interface';

function SyncCanvasForm({ id }: { id?: string }) {
  useWatchFormChange(id, useFormContext());
  return null;
}

export function ChunkerImageForm(props: INextOperatorForm) {
  return (
    <ImageForm {...props}>
      <SyncCanvasForm id={props.node?.id} />
    </ImageForm>
  );
}
