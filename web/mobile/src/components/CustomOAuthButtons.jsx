import React from 'react';
import { Button } from 'antd-mobile';

const CustomOAuthButtons = ({
  providers,
  loadingSlug = '',
  disabled = false,
  dividerText = '',
  onSelect,
}) => {
  if (!Array.isArray(providers) || providers.length === 0) {
    return null;
  }

  const busy = disabled || Boolean(loadingSlug);

  return (
    <div className='m-oauth-options'>
      {providers.map((provider) => (
        <Button
          key={provider.slug}
          block
          color='primary'
          fill='outline'
          className='m-oauth-button'
          loading={loadingSlug === provider.slug}
          disabled={busy}
          onClick={() => onSelect(provider)}
        >
          使用 {provider.name || provider.slug} 继续
        </Button>
      ))}
      {dividerText ? (
        <div className='m-oauth-divider'>{dividerText}</div>
      ) : null}
    </div>
  );
};

export default CustomOAuthButtons;
