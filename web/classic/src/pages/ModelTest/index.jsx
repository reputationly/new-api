import React, { useContext } from 'react';
import { UserContext } from '../../context/User';

const ModelTestPage = () => {
  const [userState] = useContext(UserContext);
  let storedUser;
  try {
    storedUser = JSON.parse(localStorage.getItem('user') || 'null');
  } catch {
    storedUser = null;
  }
  const userId = userState?.user?.id ?? storedUser?.id ?? 'anonymous';

  return (
    <div className='px-2 pb-4' style={{ paddingTop: '68px' }}>
      <div
        className='mx-auto w-full max-w-[1220px] overflow-hidden rounded-lg border border-[var(--semi-color-border)] bg-[var(--semi-color-bg-0)]'
        style={{ height: 'calc(100vh - 84px)', minHeight: '560px' }}
      >
        <iframe
          key={userId}
          title='模型测试'
          src='/api/model-test/start?embed=1'
          className='block h-full w-full border-0'
        />
      </div>
    </div>
  );
};

export default ModelTestPage;
