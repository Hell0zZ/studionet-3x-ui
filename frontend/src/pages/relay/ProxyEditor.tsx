import {
  ClockCircleOutlined,
  CopyOutlined,
  EyeInvisibleOutlined,
  EyeOutlined,
  UserOutlined,
} from '@ant-design/icons';
import { Alert, Button, Checkbox, Input, Select, Typography } from 'antd';
import { useRef, useState } from 'react';
import { HttpUtil } from '@/utils';
import { countries } from './countries';
import { parseProxy, proxyIPType, royalGateway, royalLifetime, royalSession } from './parse';

type ProxyInfo = {
  revision: string;
  protocol: 'socks' | 'http';
  provider: '' | 'generic' | 'iproyal';
  host: string;
  port: number;
  username: string;
  password: string;
};

export function useProxyEdit() {
  const request = useRef(0);
  const [original, setOriginal] = useState<ProxyInfo>();
  const [draft, setDraft] = useState<ProxyInfo>();
  const [confirmed, setConfirmed] = useState(false);
  const [error, setError] = useState('');
  const [importError, setImportError] = useState('');

  async function open(node?: string) {
    const seq = ++request.current;
    setOriginal(undefined);
    setDraft(undefined);
    setConfirmed(false);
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
      if (res.success && res.obj?.revision && res.obj.password) {
        setOriginal(res.obj);
        setDraft(res.obj);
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
      draft.password !== original?.password);
  const reuse = moved && draft.password === original?.password;
  let issue = '';
  if (draft && changed) {
    if (!draft.host || /[\s/@?#]/.test(draft.host)) issue = '请填写代理主机的 IP 地址或域名。';
    else if (!draft.port || draft.port > 65535) issue = '请输入 1–65535 之间的端口。';
    else if (!draft.username || draft.username.includes(':')) issue = '请填写有效的代理用户名。';
    else if (!draft.password.trim()) issue = '请填写代理密码。';
    else if (/[\p{Cc}\u2028\u2029]/u.test(draft.password)) issue = '代理密码不能含换行或控制字符。';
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
    reuse,
    confirmed,
    setConfirmed,
    canSave: !importError && !issue && (!reuse || confirmed),
    issue: importError || issue,
    setImportError,
    detected: draft && proxyIPType(draft),
  };
}

export default function ProxyEditor({
  edit,
  disabled,
  fixed,
  onImport,
  retry,
}: {
  edit: ReturnType<typeof useProxyEdit>;
  disabled: boolean;
  fixed: boolean;
  onImport: (country?: string) => void;
  retry: () => void;
}) {
  const [visible, setVisible] = useState(true);
  const { draft, setDraft, issue, error, setImportError } = edit;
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
  const update = (fields: Partial<ProxyInfo>) => {
    setImportError('');
    edit.setConfirmed(false);
    setDraft({ ...draft, ...fields });
  };
  function fill(raw: string) {
    if (!draft || !raw) return;
    const proxy = parseProxy(raw, setImportError);
    if (!proxy) return;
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

  const timed =
    !fixed &&
    draft.provider !== 'generic' &&
    royalGateway(draft.host, draft.port) &&
    royalSession(draft.password);
  const lifetime = timed && royalLifetime(draft.password);
  const passwordProps = {
    id: 'sn-proxy-password',
    'aria-label': '密码',
    disabled,
    autoComplete: 'off',
    autoCapitalize: 'none',
    autoCorrect: 'off',
    spellCheck: false,
    value: draft.password,
    maxLength: 255,
    placeholder: '请输入代理密码',
    onChange: (e: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) =>
      update({ password: e.target.value }),
  };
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
          <div className="rl-password-label">
            <label htmlFor="sn-proxy-password">密码</label>
            {lifetime && (
              <Typography.Text type="secondary">
                <ClockCircleOutlined aria-hidden /> 设定时长 {lifetime} 分钟
              </Typography.Text>
            )}
            <Button
              type="text"
              size="small"
              aria-label={visible ? '隐藏密码' : '显示密码'}
              title={visible ? '隐藏密码' : '显示密码'}
              onClick={() => setVisible(!visible)}
              icon={visible ? <EyeInvisibleOutlined aria-hidden /> : <EyeOutlined aria-hidden />}
            />
          </div>
          {visible ? (
            <Input.TextArea
              {...passwordProps}
              translate="no"
              autoSize={{ minRows: 1, maxRows: 10 }}
            />
          ) : (
            <Input type="password" {...passwordProps} autoComplete="new-password" />
          )}
          {timed && !lifetime && draft.password.includes('_lifetime-') && (
            <Typography.Text type="warning">
              未识别会话时长。倒计时支持 1–59 分钟，例如 _lifetime-30m。
            </Typography.Text>
          )}
        </div>
      </div>
      {edit.reuse && (
        <Checkbox
          disabled={disabled}
          checked={edit.confirmed}
          onChange={(e) => edit.setConfirmed(e.target.checked)}
        >
          确认将当前密码用于新代理
        </Checkbox>
      )}
      {issue && (
        <Typography.Text type="danger" role="alert">
          {issue}
        </Typography.Text>
      )}
    </div>
  );
}
