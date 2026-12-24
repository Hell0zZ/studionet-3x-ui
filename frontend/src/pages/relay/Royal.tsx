import { ClockCircleOutlined } from '@ant-design/icons';
import { Alert, Button, Form, Space, Descriptions, Typography } from 'antd';
import { useState, useEffect, useRef } from 'react';
import { HttpUtil } from '@/utils';
import { QualityLink, RoyalQuality, type RoyalInfo } from './RoyalQuality';
import { useRoyalClock, clockOffset } from './useRoyalClock';
import QualitySwitch, { type QualitySetting } from './QualitySwitch';
import { type Provider, ipdunarInfo, royalGateway, royalLifetime, royalSession } from './parse';

type Info = RoyalInfo & Record<string, unknown>;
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
export function randomSession(dunar: boolean, ...exclude: (string | undefined)[]) {
  const alphabet = dunar
    ? 'abcdefghijklmnopqrstuvwxyz0123456789'
    : 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789';
  const cutoff = 256 - (256 % alphabet.length);
  let id: string;
  do {
    id = '';
    for (const n of crypto.getRandomValues(new Uint8Array(12))) {
      if (n < cutoff) id += alphabet[n % alphabet.length];
      if (id.length === 8) break;
    }
  } while (id.length < 8 || exclude.includes(id));
  return id;
}

// This is an unsaved form value. Applying or testing it always requires a click.
export function suggestedSession(
  info: RoyalInfo,
  country: string,
  current?: string,
  previous?: string,
  dunar = false,
) {
  const q = info.quality;
  if (
    info.quality_enabled === false ||
    !q ||
    q.ip !== info.ip ||
    (q.expected_country != null && q.expected_country !== (country ?? '')) ||
    !(
      Date.parse(q.expires_at) > Math.max(Date.parse(q.checked_at), info.server_time ?? Date.now())
    ) ||
    q.unavailable ||
    q.passed !== false
  )
    return '';
  return randomSession(dunar, current, previous);
}

// The server supplies an absolute expiry. Only the visible countdown ticks, never the table.
export function RoyalCountdown({ deadline, minutes }: { deadline: number; minutes?: number }) {
  const now = useRoyalClock(deadline, true);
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

export default function Royal({
  provider,
  lock,
  qualitySetting,
}: {
  provider: Provider;
  lock: (v: boolean) => void;
  qualitySetting: QualitySetting;
}) {
  const form = Form.useFormInstance();
  const password: string = Form.useWatch('password', form) ?? '';
  const host = Form.useWatch('host', form);
  const port = Form.useWatch('port', form);
  const username = Form.useWatch('username', form);
  const protocol = Form.useWatch('protocol', form);
  const country = Form.useWatch('country', form);
  const dunar =
    provider !== 'iproyal' && (protocol === 'socks' || protocol === 'socks5h')
      ? ipdunarInfo(host, port, username)
      : undefined;
  const session = dunar
    ? dunar.session
    : provider !== 'ipdunar' && royalGateway(host, port)
      ? royalSession(password)
      : undefined;
  const input = { host, port, protocol, username, password, country };
  const [result, setResult] = useState<{
    input: typeof input;
    info?: Info;
    suggestion?: string;
    serverOffset?: number;
    error?: string;
  }>();
  const [pending, setPending] = useState('');
  const seq = useRef(0);
  useEffect(() => {
    const request = seq;
    return () => {
      request.current++;
    };
  }, [host, port, protocol, username, password, country]);
  // A newly pasted session or lifetime must never show the previous probe.
  if (
    result &&
    (result.input.password !== password ||
      result.input.host !== host ||
      result.input.country !== country ||
      result.input.port !== port ||
      result.input.protocol !== protocol ||
      result.input.username !== username)
  )
    setResult(undefined);
  else if (
    qualitySetting.enabled === false &&
    result?.info &&
    result.info.quality_enabled !== false
  )
    setResult({ input, info: { ip: result.info.ip, quality_enabled: false } });
  if (!session) return null;
  const lifetime = dunar ? dunar.duration : royalLifetime(password);
  const { info, error, suggestion, serverOffset = 0 } = result ?? {};
  async function check(change: boolean) {
    if (pending) return;
    const id = ++seq.current;
    const candidateSession = change ? suggestion || randomSession(!!dunar, session) : session;
    const candidate = { ...input };
    if (change) {
      if (dunar)
        candidate.username = username.replace(
          '-session-' + session,
          '-session-' + candidateSession,
        );
      else
        candidate.password = password.replace(
          '_session-' + session,
          '_session-' + candidateSession,
        );
    }
    setPending(change ? 'change' : 'test');
    lock(true);
    setResult(undefined);
    try {
      const msg = await HttpUtil.post<Info>('/panel/api/xray/relay/iproyal', candidate, {
        silent: true,
      });
      if (
        seq.current !== id ||
        form.getFieldValue('username') !== username ||
        form.getFieldValue('password') !== password ||
        form.getFieldValue('country') !== country
      )
        return;
      if (!msg.success || !msg.obj?.ip) {
        setResult({ input, error: '检测失败，未更换会话。请检查代理账号和连接。' });
        return;
      }
      qualitySetting.sync(msg.obj.quality_enabled, msg.obj.quality_source);
      if (change) {
        if (dunar) form.setFieldValue('username', candidate.username);
        else {
          form.resetFields(['password']);
          form.setFieldValue('password', candidate.password);
        }
      }
      setResult({
        input: candidate,
        info: msg.obj,
        suggestion: suggestedSession(msg.obj, country, candidateSession, suggestion, !!dunar),
        serverOffset: clockOffset(msg.obj.server_time),
      });
    } catch {
      if (seq.current === id) setResult({ input, error: '检测失败，请稍后再试。' });
    } finally {
      lock(false);
      setPending('');
    }
  }
  const values = { ...info, ...(info?.proxy as Record<string, unknown>) };
  return (
    <div style={{ marginBottom: 18 }}>
      <Space orientation="vertical" style={{ width: '100%' }} size={12}>
        <Space wrap>
          <Typography.Text strong>
            {dunar ? 'ipdunar · 手动换 IP' : 'IPRoyal 动态住宅'}
          </Typography.Text>
          <Typography.Text type="secondary">当前会话 {session}</Typography.Text>
          {lifetime && (
            <Typography.Text type="secondary">
              <ClockCircleOutlined aria-hidden /> 设定时长 {lifetime} 分钟
            </Typography.Text>
          )}
        </Space>
        <Space wrap>
          <Button
            disabled={!username || !password || !!pending || qualitySetting.busy}
            loading={pending === 'test'}
            onClick={() => check(false)}
          >
            检测当前 IP
          </Button>
          <Button
            type="primary"
            disabled={!username || !password || !!pending || qualitySetting.busy}
            loading={pending === 'change'}
            onClick={() => check(true)}
          >
            换一个会话并检测
          </Button>
          <QualitySwitch setting={qualitySetting} disabled={!!pending} preview />
        </Space>
        <Typography.Text type="secondary">
          只更换会话号，保留国家和时长。动态 IP 可能重复或提前变化。检测会消耗代理流量。
        </Typography.Text>
        {error && <Alert type="error" title={error} showIcon />}
        {info && !pending && !error && (
          <>
            <Space wrap>
              <Typography.Text strong>实测出口 {info.ip}</Typography.Text>
              <QualityLink source={qualitySetting.source} ip={info.ip} />
            </Space>
            {qualitySetting.enabled === false || info.quality_enabled === false ? (
              <Typography.Text type="secondary">
                {qualitySetting.enabled === false ? 'IP 质量查询已关闭' : '本次未查询 IP 质量'}
              </Typography.Text>
            ) : (
              <>
                <RoyalQuality
                  ip={info.ip}
                  source={qualitySetting.source}
                  country={country}
                  quality={info.quality}
                  serverOffset={serverOffset}
                  failureHint={
                    suggestion && (
                      <Typography.Text type="warning" role="status">
                        已生成新会话号 <Typography.Text code>{suggestion}</Typography.Text>
                        ，点击「换一个会话并检测」后使用。
                      </Typography.Text>
                    )
                  }
                />
                {info.quality ? (
                  <Typography.Text type="secondary">
                    {[info.country_name, info.city_name, info.as].filter(Boolean).join(' · ')}
                  </Typography.Text>
                ) : (
                  <Descriptions
                    size="small"
                    column={{ xs: 1, sm: 2 }}
                    items={Object.entries(fields)
                      .filter(([k]) => values[k] != null)
                      .map(([k, label]) => ({
                        key: k,
                        label,
                        children:
                          typeof values[k] === 'boolean'
                            ? values[k]
                              ? '是'
                              : '否'
                            : String(values[k]),
                      }))}
                  />
                )}
              </>
            )}
          </>
        )}
      </Space>
    </div>
  );
}
