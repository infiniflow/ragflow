import { IArtifact } from '@/interfaces/database/dataset';
import { useCallback, useState } from 'react';

export function useCompilationArtifact() {
  const [selectedArtifact, setSelectedArtifact] = useState<IArtifact | null>(
    null,
  );

  const handleSelectArtifact = useCallback((artifact: IArtifact) => {
    setSelectedArtifact(artifact);
  }, []);

  const clearSelectedArtifact = useCallback(() => {
    setSelectedArtifact(null);
  }, []);

  return {
    selectedArtifact,
    handleSelectArtifact,
    clearSelectedArtifact,
  };
}
