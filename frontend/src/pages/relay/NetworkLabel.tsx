import { Alert, Tag } from 'antd';

export type NetworkInfo = { kind: 'isp' | 'hosting' | 'unknown'; asn?: number; reason: string };
const labels = {
  hosting: ['不符合 · Hosting', 'red', 'error'],
  isp: ['初筛通过 · ISP', 'green', 'success'],
  unknown: ['待核实', 'orange', 'warning'],
} as const;
export function NetworkLabel({
  network,
  compact = false,
}: {
  network?: NetworkInfo;
  compact?: boolean;
}) {
  const [label, color, type] = labels[network?.kind ?? 'unknown'] ?? labels.unknown;
  const text = label + (network?.asn ? ' · AS' + network.asn : '');
  const detail = network?.reason ?? '没有可用的网络分类';
  return compact ? (
    <div>
      <Tag title={detail} color={color}>
        {text}
      </Tag>
    </div>
  ) : (
    <Alert type={type} showIcon title={text} description={detail} />
  );
}
