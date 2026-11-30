import { useTranslate } from '@/hooks/common-hooks';
import React from 'react';

const FileError = ({ children }: React.PropsWithChildren) => {
  const { t } = useTranslate('fileManager');
  return (
    <div className="flex items-center justify-center min-h-screen">
      <div className="bg-state-error-5 border border-state-error rounded-lg p-4 shadow-sm">
        <div className="flex ml-3">
          <div className="text-state-error font-medium">
            {children || t('fileError')}
          </div>
        </div>
      </div>
    </div>
  );
};

export default FileError;

/*
 * Enterprise modifications - keep on sync from open-source ragflow.
 * - Use the theme error color in light mode and retain white text in dark mode
 *   for readable contrast on the light error background. This shared component
 *   is imported directly by OSS previewers, so the fix cannot live in an
 *   enterprise overlay without changing additional upstream files.
 */
