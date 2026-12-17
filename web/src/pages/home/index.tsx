import { PageFrame } from '@/components/page-frame';
import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { NextBanner } from './banner';
import { Recents } from './recents';
import { Templates } from './templates';

const Home = () => {
  return (
    <div className="h-full pt-2.5">
      <PageFrame className="overflow-y-auto rounded-xl border border-border-default px-5 py-3">
        <article className="w-full space-y-10 pb-8">
          <NextBanner />
          <Recents />
          {!IS_DESKTOP_BUILD && <Templates />}
        </article>
      </PageFrame>
    </div>
  );
};

export default Home;
