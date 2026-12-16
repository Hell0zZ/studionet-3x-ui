import { ClockCircleOutlined } from '@ant-design/icons';
import { Alert, Button, Form, Space, Descriptions, Typography } from 'antd';
import { useState, useEffect, useRef } from 'react';
import { HttpUtil } from '@/utils';

type Info = Record<string, unknown>;
const fields: Record<string, string> = {
  country_name: '国家',
  region_name: '地区',
  city_name: '城市',
  latitude: '纬度',
  longitude: '经度',
  isp: '运营商',
  domain: '域名',
  zip_code: '邮编',
  time_zone: '时区',
  net_speed: '网络类型',
  usage_type: '用途',
  asn: 'ASN',
  as: '所属网络',
  as_domain: '网络域名',
  as_cidr: '网段',
  is_proxy: '数据库代理标记',
  proxy_type: '代理类型',
  last_seen: '上次发现（天）',
  provider: '提供商',
  threat: '威胁',
  fraud_score: '风险分',
};
export function randomSession() {
  const alphabet = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789';
  let id = '';
  while (id.length < 8) {
    for (const n of crypto.getRandomValues(new Uint8Array(12))) {
      if (n < 248) id += alphabet[n % 62];
      if (id.length === 8) break;
    }
  }
  return id;
}

// The server supplies an absolute expiry. Only the visible countdown ticks, never the table.
export function RoyalCountdown({ deadline, minutes }: { deadline: number; minutes?: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    let timer: number | undefined;
    function tick() {
      window.clearTimeout(timer);
      if (document.hidden) return;
      const time = Date.now();
      setNow(time);
      const left = deadline - time;
      if (left > 0) timer = window.setTimeout(tick, left % 1000 || 1000);
    }
    tick();
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', tick);
    };
  }, [deadline]);
  const left = Math.max(0, Math.ceil((deadline - now) / 1000));
  const value =
    String(Math.floor(left / 60)).padStart(2, '0') + ':' + String(left % 60).padStart(2, '0');
  const hint = left
    ? '预计剩余时间' +
      (minutes ? '（会话时长 ' + minutes + ' 分钟）' : '') +
      '，实际 IP 可能提前变化'
    : '预计已到期，可检测当前 IP';
  return (
    <span
      className="rl-royal-clock"
      role="timer"
      data-expired={!left}
      title={hint}
      aria-label={hint + '，' + value}
    >
      <ClockCircleOutlined aria-hidden />
      {value}
    </span>
  );
}

export default function Royal({ lock }: { lock: (v: boolean) => void }) {
  const form = Form.useFormInstance();
  const password: string = Form.useWatch('password', form) ?? '';
  const host = Form.useWatch('host', form);
  const port = Form.useWatch('port', form);
  const username = Form.useWatch('username', form);
  const protocol = Form.useWatch('protocol', form);
  const session = /_session-([A-Za-z0-9]{8})(?=_|$)/.exec(password)?.[1];
  const input = { host, port, protocol, username, password };
  const [result, setResult] = useState<{ input: typeof input; info?: Info; error?: string }>();
  const [pending, setPending] = useState('');
  const seq = useRef(0);
  useEffect(() => {
    const request = seq;
    return () => {
      request.current++;
    };
  }, [host, port, protocol, username, password]);
  // A newly pasted session or lifetime must never show the previous probe.
  if (
    result &&
    (result.input.password !== password ||
      result.input.host !== host ||
      result.input.port !== port ||
      result.input.protocol !== protocol ||
      result.input.username !== username)
  )
    setResult(undefined);
  if (
    host?.toLowerCase() !== 'geo.iproyal.com' ||
    Number(port) !== 12321 ||
    !session ||
    password.split('_session-').length !== 2
  )
    return null;
  const lifetime =
    password.split('_lifetime-').length === 2
      ? /_lifetime-([1-9]|[1-5][0-9])m(?=_|$)/.exec(password)?.[1]
      : undefined;
  const { info, error } = result ?? {};
  async function check(change: boolean) {
    if (pending) return;
    const id = ++seq.current;
    const candidate = change
      ? password.replace('_session-' + session, '_session-' + randomSession())
      : password;
    setPending(change ? 'change' : 'test');
    lock(true);
    setResult(undefined);
    try {
      const msg = await HttpUtil.post<Info>(
        '/panel/api/xray/relay/iproyal',
        { ...input, password: candidate },
        { silent: true },
      );
      if (seq.current !== id || form.getFieldValue('password') !== password) return;
      if (!msg.success || !msg.obj?.ip) {
        setResult({ input, error: '检测失败，未更换会话。请检查代理账号和连接。' });
        return;
      }
      if (change) {
        form.resetFields(['password']);
        form.setFieldValue('password', candidate);
      }
      setResult({ input: { ...input, password: candidate }, info: msg.obj });
    } catch {
      if (seq.current === id) setResult({ input, error: '检测失败，请稍后再试。' });
    } finally {
      lock(false);
      setPending('');
    }
  }
  const values = { ...info, ...(info?.proxy as Info) };
  return (
    <div style={{ marginBottom: 18 }}>
      <Space direction="vertical" style={{ width: '100%' }} size={12}>
        <Space wrap>
          <Typography.Text strong>IPRoyal 动态住宅</Typography.Text>
          <Typography.Text type="secondary">当前会话 {session}</Typography.Text>
          {lifetime && (
            <Typography.Text type="secondary">
              <ClockCircleOutlined aria-hidden /> 设定时长 {lifetime} 分钟
            </Typography.Text>
          )}
        </Space>
        <Space wrap>
          <Button
            disabled={!username || !!pending}
            loading={pending === 'test'}
            onClick={() => check(false)}
          >
            检测当前 IP
          </Button>
          <Button
            type="primary"
            disabled={!username || !!pending}
            loading={pending === 'change'}
            onClick={() => check(true)}
          >
            换一个会话并检测
          </Button>
        </Space>
        <Typography.Text type="secondary">
          只更换会话号，保留国家和时长。动态 IP 可能重复或提前变化。检测会消耗代理流量。
        </Typography.Text>
        {error && <Alert type="warning" title={error} />}
        {info && !pending && !error && (
          <>
            <Space wrap>
              <Typography.Text strong>实测出口 {String(info.ip)}</Typography.Text>
              <a
                target="_blank"
                rel="noreferrer"
                href={'https://www.ip2location.com/' + encodeURIComponent(String(info.ip))}
              >
                查看 IP2Location 详情 ↗
              </a>
            </Space>
            <Descriptions
              size="small"
              column={{ xs: 1, sm: 2 }}
              items={Object.entries(fields)
                .filter(([k]) => values[k] != null)
                .map(([k, label]) => ({
                  key: k,
                  label,
                  children:
                    typeof values[k] === 'boolean' ? (values[k] ? '是' : '否') : String(values[k]),
                }))}
            />
            <Typography.Text type="secondary">
              {!info.country_code
                ? '暂时无法获取位置详情。'
                : info.fraud_score == null
                  ? 'IP2Location 未提供风险分，未返回的项目不显示。'
                  : '数据来自 IP2Location。'}
            </Typography.Text>
          </>
        )}
      </Space>
    </div>
  );
}
