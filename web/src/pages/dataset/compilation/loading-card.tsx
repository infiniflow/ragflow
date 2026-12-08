import { SkeletonCard } from '@/components/skeleton-card';

export function CompilationLoadingCard() {
  return (
    <div className="flex-1 min-h-0 flex flex-col p-8">
      <SkeletonCard className="flex-1" />
    </div>
  );
}
