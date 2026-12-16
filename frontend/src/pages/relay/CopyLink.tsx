import {
  CheckOutlined,
  CopyOutlined,
  LinkOutlined,
  FileTextOutlined,
  CodeOutlined,
} from '@ant-design/icons';
import { Button, Input, Space, Typography } from 'antd';
import { useState } from 'react';
import { ClipboardManager } from '@/utils';

export async function copyLink(link: string) {
  return ClipboardManager.copyText(link).catch(() => false);
}

type Props = { link: string; yaml?: string; http?: string };
export default function CopyLink({ link, yaml, http }: Props) {
  const [status, setStatus] = useState<{ name: string; ok: boolean }>();
  const [pending, setPending] = useState(false);
  const options = http
    ? [
        { name: 'SOCKS5 链接', hint: 'SOCKS5', icon: <LinkOutlined />, value: link },
        { name: 'HTTP 链接', hint: 'HTTP', icon: <LinkOutlined />, value: http },
      ]
    : [
        {
          name: 'Clash',
          hint: '完整 YAML 配置 · 适用于 OpenClash / Mihomo',
          icon: <FileTextOutlined />,
          value: yaml,
        },
        {
          name: 'V2ray',
          hint: 'VLESS 链接 · 在 v2rayN / v2rayNG 从剪贴板导入',
          icon: <LinkOutlined />,
          value: link,
        },
        {
          name: 'PassWall2',
          hint: 'VLESS 链接 · 在软路由中导入节点，选择 Xray 内核',
          icon: <CodeOutlined />,
          value: link,
        },
      ];
  return (
    <div className="rl-copy-options">
      {options.map(({ name, hint, icon, value }) => {
        if (!value) return null;
        const current = status?.name === name ? status : undefined;
        return (
          <div key={name}>
            <Button
              className="rl-copy-choice"
              block
              disabled={pending}
              onClick={async () => {
                setPending(true);
                const ok = await copyLink(value);
                setStatus({ name, ok });
                setPending(false);
              }}
            >
              {icon}
              <span className="rl-copy-description">
                <strong>{name}</strong>
                <small>{hint}</small>
              </span>
              <span className="rl-copy-action">
                {current?.ok ? (
                  <>
                    <CheckOutlined /> 已复制
                  </>
                ) : (
                  <>
                    <CopyOutlined /> 复制
                  </>
                )}
              </span>
            </Button>
            {current && !current.ok && (
              <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                <Typography.Text type="warning">复制失败，请手动选择并复制。</Typography.Text>
                <Input.TextArea
                  readOnly
                  aria-label={value === link && !http ? 'VLESS 链接' : name}
                  value={value}
                  autoSize={{ minRows: 2, maxRows: 6 }}
                  onFocus={(e) => e.target.select()}
                />
              </Space>
            )}
          </div>
        );
      })}
    </div>
  );
}
