import { CheckCircleFilled, CloseCircleFilled, ExclamationCircleFilled } from '@ant-design/icons';
import { Button, Descriptions, Modal, Space, Tag, Typography } from 'antd';
import { useState, type ReactNode } from 'react';
import { useRoyalClock } from './useRoyalClock';
import type { QualitySource } from './QualitySwitch';

export type IPQuality = {
  ip: string;
  expected_country?: string;
  checked_at: string;
  expires_at: string;
  passed: boolean;
  reasons: string[];
  unavailable?: boolean;
  geo?: Record<string, string>;
  proxy?: Record<string, string>;
  flags?: Record<string, boolean>;
  fraud_score?: number;
  country_code?: string;
  country_name?: string;
  city_name?: string;
  as?: string;
  usage_type?: string;
  as_usage_type?: string;
  is_proxy?: boolean;
};

export type RoyalInfo = {
  ipdunar_ref?: string;
  ip: string;
  country_name?: string;
  city_name?: string;
  as?: string;
  server_time?: number;
  quality_enabled?: boolean;
  quality_source?: QualitySource;
  quality?: IPQuality;
};

export function QualityLink({
  ip,
  source,
  display = 'source',
}: {
  ip: string;
  source?: QualitySource;
  display?: 'source' | 'ip' | 'exit';
}) {
  const exit = display === 'exit' ? '实测出口 ' + ip : ip;
  if (!source) return display === 'source' ? null : <span>{exit}</span>;
  const label =
    display === 'source' ? source.label : display === 'ip' ? ip : exit + ' · ' + source.label;
  return (
    <a href={source.url + encodeURIComponent(ip)} target="_blank" rel="noreferrer">
      {label} ↗
    </a>
  );
}

const labels: Record<string, string> = {
  Permalink: '永久链接',
  'IP Address': 'IP 地址',
  Country: '国家或地区',
  Region: '省州',
  City: '城市',
  'Coordinates of City': '城市坐标',
  ISP: '运营商',
  'Local Time': '当地时间',
  Domain: '域名',
  'Net Speed': '网络类型',
  'IDD & Area Code': '国际冠码与区号',
  'ZIP Code': '邮编',
  'Weather Station': '气象站',
  'Mobile Carrier': '移动运营商',
  'Mobile Country Code': '移动国家码',
  'Mobile Network Code': '移动网络码',
  Elevation: '海拔',
  'Usage Type': '用途',
  'Address Type': '地址类型',
  Category: '类别',
  District: '区县',
  ASN: '自治系统号',
  'AS Domain': '自治系统域名',
  'AS CIDR': '自治系统网段',
  'AS Usage Type': '自治系统用途',
  'Olson Time Zone': 'Olson 时区',
  'Anonymous Proxy': '匿名代理',
  'Proxy Country': '代理国家或地区',
  'Proxy Region': '代理省州',
  'Proxy City': '代理城市',
  'Proxy ISP': '代理运营商',
  'Proxy Domain': '代理域名',
  'Proxy Usage Type': '代理用途',
  'Proxy Type': '代理类型',
  'Proxy ASN': '代理自治系统号',
  Threat: '威胁',
  'Last Seen': '最近发现',
  Provider: '服务商',
  'Fraud Score': '风险分',
  is_proxy: '代理',
  is_vpn: 'VPN',
  is_tor: 'Tor 网络',
  is_data_center: '数据中心',
  is_public_proxy: '公共代理',
  is_web_proxy: '网页代理',
  is_web_crawler: '网络爬虫',
  is_ai_crawler: 'AI 爬虫',
  is_bogon: '保留地址',
  is_residential_proxy: '住宅代理',
  is_consumer_privacy_network: '个人隐私网络',
  is_enterprise_private_network: '企业专用网络',
  is_spammer: '垃圾邮件来源',
  is_scanner: '扫描器',
  is_botnet: '僵尸网络',
};

type Fields = Record<string, string | number | boolean | undefined>;

function Section({ title, values }: { title: string; values: Fields }) {
  const keys = [...new Set([...Object.keys(labels), ...Object.keys(values)])];
  const items = keys
    .filter((key) => Object.hasOwn(values, key) && values[key] != null)
    .map((key) => {
      const value = values[key];
      return {
        key,
        label: Object.hasOwn(labels, key) ? labels[key] : key,
        children:
          typeof value === 'boolean' ? (value ? '是' : '否') : value || value === 0 ? value : '—',
      };
    });
  if (!items.length) return null;
  return <Descriptions bordered size="small" column={1} title={title} items={items} />;
}

// The one-minute lifetime of a failed lookup is not a quality verdict.
// Keep the last outcome visible without echoing raw service errors.
function lookupFailure(reasons: string[]) {
  if (reasons?.some((reason) => /限制查询|查询受限|限流/.test(reason)))
    return { label: '查询受限', reason: '质量服务限制查询，请稍后再测。' };
  const reason = reasons?.find(
    (text) => text === '本次出口测量失败，上次 IP 未复核' || text === '未获取到有效的公网 IPv4',
  );
  return { label: '查询失败', reason: reason || '质量服务暂时不可用' };
}

type QualityProps = {
  ip: string;
  source?: QualitySource;
  country?: string;
  quality?: IPQuality;
  serverOffset: number;
  sessionExpiry?: number;
  compact?: boolean;
  invalid?: string;
  failureHint?: ReactNode;
};

export function RoyalQuality({
  ip,
  source,
  country,
  quality,
  serverOffset,
  sessionExpiry,
  compact,
  invalid,
  failureHint,
}: QualityProps) {
  const [open, setOpen] = useState(false);
  // Never show even the details of a report for another IP or session.
  const mismatch =
    quality?.expected_country != null && quality.expected_country !== (country ?? '');
  const report = !invalid && !mismatch && ip && quality?.ip === ip ? quality : undefined;
  const checked = Date.parse(report?.checked_at ?? '');
  const expires = Date.parse(report?.expires_at ?? '');
  const deadline = Math.min(expires, sessionExpiry ?? Infinity) - serverOffset;
  const unavailable = report?.unavailable ? lookupFailure(report.reasons) : undefined;
  const now = useRoyalClock(unavailable ? NaN : deadline);
  if (!quality && !invalid && compact)
    return <Typography.Text type="secondary">质量待测</Typography.Text>;

  const checkedTime = Number.isFinite(checked) && '查询时间 ' + new Date(checked).toLocaleString();
  const valid =
    !unavailable &&
    expires > checked &&
    Number.isFinite(deadline) &&
    typeof report?.passed === 'boolean';
  const expired = valid && now >= deadline;
  const current = valid && !expired ? report : undefined;
  const failure = current?.passed === false;
  const label =
    unavailable?.label ??
    (expired ? '质量已过期' : !current ? '质量未知' : current.passed ? '质量通过' : '质量未通过');
  const reason =
    invalid ||
    unavailable?.reason ||
    (mismatch
      ? '出口国家已变化，请重新检测。'
      : quality && !report
        ? '出口 IP 已变化，请重新检测。'
        : expired
          ? '会话或质量报告已过期，请重新检测。'
          : current
            ? current.reasons?.join(' · ')
            : '无法确认 IP 质量，请稍后重试。');
  const tag = (
    <Tag
      color={!current ? 'warning' : failure ? 'error' : 'success'}
      icon={
        !current ? (
          <ExclamationCircleFilled aria-hidden />
        ) : failure ? (
          <CloseCircleFilled aria-hidden />
        ) : (
          <CheckCircleFilled aria-hidden />
        )
      }
    >
      {label}
    </Tag>
  );
  return (
    <div className="rl-quality">
      <Space size={6} wrap>
        {tag}
        {current?.fraud_score != null && (
          <Typography.Text>风险分 {current.fraud_score}</Typography.Text>
        )}
        {ip && (
          <Button
            type="link"
            size="small"
            aria-label={'查看 ' + ip + ' 质量详情'}
            onClick={() => setOpen(true)}
          >
            详情
          </Button>
        )}
        {compact && failure && failureHint}
      </Space>
      {!compact && (
        <>
          {reason && <Typography.Text type="secondary">{reason}</Typography.Text>}
          {checkedTime && <Typography.Text type="secondary">{checkedTime}</Typography.Text>}
          {failure && failureHint}
        </>
      )}
      <Modal
        title={'IP 质量详情 · ' + ip}
        open={open}
        onCancel={() => setOpen(false)}
        width={860}
        footer={null}
        destroyOnHidden
      >
        <div className="rl-quality-detail">
          <Space wrap>
            {tag}
            <QualityLink source={source} ip={ip} />
            {checkedTime && <Typography.Text type="secondary">{checkedTime}</Typography.Text>}
          </Space>
          {reason && <Typography.Text>{reason}</Typography.Text>}
          {source?.criteria && (
            <Typography.Text type="secondary">{source.criteria}</Typography.Text>
          )}
          {current && (
            <div className="rl-quality-tables">
              <Section
                title="地理与网络"
                values={{
                  Country: current.country_name || current.country_code,
                  City: current.city_name,
                  所属网络: current.as,
                  'Usage Type': current.usage_type,
                  'AS Usage Type': current.as_usage_type,
                  ...current.geo,
                }}
              />
              <div className="rl-quality-risk">
                <Section
                  title="代理与风险"
                  values={{ 'Fraud Score': current.fraud_score, ...current.proxy }}
                />
                <Section
                  title="代理标记"
                  values={{ is_proxy: current.is_proxy, ...current.flags }}
                />
              </div>
            </div>
          )}
        </div>
      </Modal>
    </div>
  );
}
