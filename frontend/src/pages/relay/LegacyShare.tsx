import { Alert, Button, Popconfirm, Space, Typography, Input } from 'antd';
import { useState } from 'react';
import { HttpUtil } from '@/utils';
import { copyLink } from './CopyLink';
import { shareSS } from './share';

type Access = { port: number; password?: string };
export default function LegacyShare({
  node,
  label,
  address,
}: {
  node: string;
  label: string;
  address: string;
}) {
  const [access, setAccess] = useState<Access>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState<boolean>();
  async function request(action: 'get' | 'enable' | 'disable') {
    setPending(true);
    setCopied(undefined);
    setError('');
    try {
      const res = await HttpUtil.post<Access>(
        '/panel/api/xray/relay/ss',
        { node, action },
        { silent: true },
      );
      if (!res.success || !res.obj) {
        setError(res.msg || '操作失败，请刷新重试');
        setAccess(undefined);
        return;
      }
      setAccess(res.obj);
    } catch {
      setError('无法确认入口状态，请重试');
      setAccess(undefined);
    } finally {
      setPending(false);
    }
  }
  const ss = access?.password ? shareSS(label, address, access.port, access.password) : null;
  return (
    <Space orientation="vertical" style={{ width: '100%' }}>
      {!access ? (
        <Button block loading={pending} onClick={() => request('get')}>
          旧设备兼容 · PassWall2 / Shadowsocks
        </Button>
      ) : (
        <>
          <Typography.Text strong>
            Shadowsocks · 仅 TCP {access.port ? ' · 端口 ' + access.port : ''}
          </Typography.Text>
          {ss ? (
            <>
              <Typography.Text type="secondary">
                旧版 PassWall2 请选择 ss-local，使用下方 SS 链接。上方二维码仍为 VLESS。
              </Typography.Text>
              <Space wrap>
                <Button
                  type="primary"
                  disabled={pending}
                  onClick={async () => setCopied(await copyLink(ss.link))}
                >
                  {copied ? '已复制' : '复制 SS 链接'}
                </Button>
                <Button
                  download={label + '-SS.yaml'}
                  href={'data:text/yaml;charset=utf-8,' + encodeURIComponent(ss.yaml)}
                >
                  下载 SS Clash YAML
                </Button>
              </Space>
              {copied === false && (
                <Input readOnly value={ss.link} onFocus={(e) => e.target.select()} />
              )}
            </>
          ) : access.port ? (
            <Typography.Text type="warning">
              入口不可用，请确认节点已启用且端口未被占用。
            </Typography.Text>
          ) : (
            <Typography.Text type="secondary">
              为旧路由器增加独立 TCP 端口，请在防火墙放行。沿用当前节点出口，原链接和订阅保持不变。
            </Typography.Text>
          )}
          <Popconfirm
            title={access.port ? '关闭后原 SS 链接立即失效' : '开启 SS 兼容入口？'}
            description="操作会重启 Xray，所有节点将短暂断线。"
            onConfirm={() => request(access.port ? 'disable' : 'enable')}
          >
            <Button danger={!!access.port} loading={pending}>
              {access.port ? '关闭 SS 入口' : '开启 SS 入口'}
            </Button>
          </Popconfirm>
        </>
      )}
      {error && <Alert type="error" title={error} />}
    </Space>
  );
}
