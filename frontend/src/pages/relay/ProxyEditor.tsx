import { CopyOutlined, LockOutlined, UserOutlined } from '@ant-design/icons';
import { Alert, Button, Input, Select, Typography } from 'antd';
import { useRef, useState } from 'react';
import { HttpUtil } from '@/utils';
import { countries } from './countries';
import { parseProxy, proxyIPType, royalGateway, royalSession } from './parse';

type ProxyInfo = {
  revision: string;
  protocol: 'socks' | 'http';
  provider: '' | 'generic' | 'iproyal';
  host: string;
  port: number;
  username: string;
};
type Draft = ProxyInfo & { password: string };

export function useProxyEdit() {
  const request = useRef(0);
  const [original, setOriginal] = useState<ProxyInfo>();
  const [draft, setDraft] = useState<Draft>();
  const [error, setError] = useState('');
  const [importError, setImportError] = useState('');

  async function open(node?: string) {
    const seq = ++request.current;
    setOriginal(undefined);
    setDraft(undefined);
    setError('');
    setImportError('');
    if (!node) return;
    try {
      const res = await HttpUtil.get<ProxyInfo>(
        '/panel/api/xray/relay/' + encodeURIComponent(node) + '/proxy',
        undefined,
        { silent: true },
      );
      if (seq !== request.current) return;
      if (res.success && res.obj?.revision) {
        setOriginal(res.obj);
        setDraft({ ...res.obj, password: '' });
        return;
      }
    } catch {
      // Metadata can still be edited independently.
    }
    if (seq === request.current) setError('代理信息读取失败');
  }

  const moved =
    !!draft &&
    (draft.host !== original?.host ||
      draft.port !== original.port ||
      draft.protocol !== original.protocol);
  const changed =
    !!draft &&
    (moved ||
      draft.username !== original?.username ||
      draft.provider !== original?.provider ||
      !!draft.password);
  let issue = '';
  if (draft && changed) {
    if (!draft.host || /[\s/@?#]/.test(draft.host)) issue = '请填写代理主机的 IP 地址或域名。';
    else if (!draft.port || draft.port > 65535) issue = '请输入 1–65535 之间的端口。';
    else if (!draft.username || draft.username.includes(':')) issue = '请填写有效的代理用户名。';
    else if (moved && !draft.password) issue = '更改主机、端口或协议后，请重新填写密码。';
    else if (
      draft.provider === 'iproyal' &&
      (!royalGateway(draft.host, draft.port) ||
        (draft.password.includes('_session-') && !royalSession(draft.password)))
    ) {
      issue = '请核对 IPRoyal 网关和会话号，或将服务商改为自动识别。';
    }
  }
  return {
    draft,
    setDraft,
    open,
    error,
    changed,
    moved,
    issue: importError || issue,
    setImportError,
    detected: draft && proxyIPType(draft),
  };
}

export default function ProxyEditor({
  edit,
  disabled,
  onImport,
  retry,
}: {
  edit: ReturnType<typeof useProxyEdit>;
  disabled: boolean;
  onImport: (country?: string) => void;
  retry: () => void;
}) {
  const [visible, setVisible] = useState(false);
  const { draft, setDraft, moved, issue, error, setImportError } = edit;
  if (error)
    return (
      <Alert
        type="warning"
        title={error}
        action={
          <Button size="small" disabled={disabled} onClick={retry}>
            重新读取
          </Button>
        }
      />
    );
  if (!draft) return <Typography.Text type="secondary">正在读取代理信息…</Typography.Text>;
  const update = (fields: Partial<Draft>) => {
    setImportError('');
    setDraft({ ...draft, ...fields });
  };
  function fill(raw: string) {
    if (!draft || !raw) return;
    const proxy = parseProxy(raw, setImportError);
    if (!proxy) return;
    setVisible(false);
    const royal = royalGateway(proxy.host, proxy.port);
    const provider = !royal && draft.provider === 'iproyal' ? '' : draft.provider;
    const protocol =
      proxy.protocol === 'socks'
        ? 'socks'
        : proxy.protocol === 'http' || /^http:\/\//i.test(raw.trim())
          ? 'http'
          : draft.protocol;
    update({ ...proxy, protocol, provider });
    const code =
      royal && provider !== 'generic'
        ? /(?:^|_)country-([a-z]{2})(?:_|$)/i.exec(proxy.password)?.[1].toUpperCase()
        : undefined;
    onImport(countries.find((c) => c.value === code)?.value);
  }

  return (
    <div className="rl-proxy-edit">
      <div className="rl-proxy-title">
        <strong>代理信息</strong>
        <Select
          aria-label="代理服务商"
          disabled={disabled}
          value={draft.provider}
          onChange={(provider) => update({ provider })}
          options={[
            { value: '', label: '服务商 · 自动识别' },
            { value: 'iproyal', label: 'IPRoyal 动态住宅' },
            { value: 'generic', label: '其他服务商（通用）' },
          ]}
        />
      </div>
      <Input.Password
        aria-label="快速导入"
        className="rl-proxy-import"
        prefix={<CopyOutlined aria-hidden />}
        visibilityToggle={false}
        value=""
        disabled={disabled}
        autoComplete="new-password"
        placeholder="快速导入 · 粘贴代理信息或 curl 命令"
        onPaste={(e) => {
          e.preventDefault();
          fill(e.clipboardData.getData('text/plain'));
        }}
        onChange={(e) => fill(e.target.value)}
      />
      <div className="rl-proxy-address">
        <div>
          <label htmlFor="sn-protocol">出站协议</label>
          <Select
            id="sn-protocol"
            aria-label="出站协议"
            disabled={disabled}
            value={draft.protocol}
            options={[
              { label: 'SOCKS5', value: 'socks' },
              { label: 'HTTP', value: 'http' },
            ]}
            onChange={(protocol) => update({ protocol })}
          />
        </div>
        <div>
          <label htmlFor="sn-proxy-host">主机</label>
          <Input
            id="sn-proxy-host"
            aria-label="主机"
            disabled={disabled}
            autoComplete="off"
            value={draft.host}
            maxLength={253}
            placeholder="IP 地址或域名"
            onChange={(e) => update({ host: e.target.value.trim() })}
          />
        </div>
        <div>
          <label htmlFor="sn-proxy-port">端口</label>
          <Input
            id="sn-proxy-port"
            aria-label="端口"
            disabled={disabled}
            inputMode="numeric"
            value={draft.port || ''}
            placeholder="1–65535"
            onChange={(e) => {
              const value = e.target.value.trim();
              update({ port: /^\d{1,5}$/.test(value) ? Number(value) : 0 });
            }}
          />
        </div>
      </div>
      <div className="rl-proxy-accounts">
        <div>
          <label htmlFor="sn-proxy-username">用户名</label>
          <Input
            id="sn-proxy-username"
            aria-label="用户名"
            disabled={disabled}
            autoComplete="off"
            prefix={<UserOutlined aria-hidden />}
            value={draft.username}
            maxLength={255}
            onChange={(e) => update({ username: e.target.value })}
          />
        </div>
        <div>
          <label htmlFor="sn-proxy-password">密码</label>
          <Input.Password
            id="sn-proxy-password"
            aria-label="密码"
            disabled={disabled}
            prefix={<LockOutlined aria-hidden />}
            autoComplete="new-password"
            visibilityToggle={{ visible, onVisibleChange: setVisible }}
            value={draft.password}
            maxLength={255}
            placeholder={moved ? '请填写新代理密码' : '留空保留原密码'}
            onChange={(e) => update({ password: e.target.value })}
          />
        </div>
      </div>
      {issue && (
        <Typography.Text type="danger" role="alert">
          {issue}
        </Typography.Text>
      )}
    </div>
  );
}
