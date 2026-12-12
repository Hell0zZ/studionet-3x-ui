import { CheckOutlined, CopyOutlined } from '@ant-design/icons';
import { Button, Input, Space, Typography } from 'antd';
import { useState } from 'react';
import { ClipboardManager } from '@/utils';

export async function copyLink(link: string) {
  return ClipboardManager.copyText(link).catch(() => false);
}

export default function CopyLink({
  link,
  protocol,
  failed = false,
}: {
  link: string;
  protocol: string;
  failed?: boolean;
}) {
  const [status, setStatus] = useState(failed ? 'failed' : '');
  return (
    <Space orientation="vertical" size={4} style={{ width: '100%' }}>
      <Button
        icon={status === 'copied' ? <CheckOutlined aria-hidden /> : <CopyOutlined aria-hidden />}
        onClick={async () => setStatus((await copyLink(link)) ? 'copied' : 'failed')}
      >
        {status === 'copied' ? protocol + ' 链接已复制' : '复制 ' + protocol + ' 链接'}
      </Button>
      {status === 'failed' && (
        <>
          <Typography.Text type="warning">复制失败，请手动选择并复制链接。</Typography.Text>
          <Input
            readOnly
            aria-label={protocol + ' 链接'}
            value={link}
            onFocus={(e) => e.target.select()}
          />
        </>
      )}
    </Space>
  );
}
