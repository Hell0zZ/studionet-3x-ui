import { PushpinOutlined, SwapOutlined } from '@ant-design/icons';
import { Select, Tag, Typography } from 'antd';
import type { IPChoice, IPType } from './parse';

export const ipTypeNames = { static: '静态 IP', dynamic: '动态 IP', unknown: '类型待确认' };

export function IPTypeSelect({
  detected,
  manual,
  onChange,
  disabled,
  id,
}: {
  detected?: IPType;
  manual?: IPChoice;
  onChange: (value?: IPChoice) => void;
  disabled?: boolean;
  id?: string;
}) {
  const selected = manual ?? detected;
  return (
    <Select<IPChoice | 'auto'>
      id={id}
      aria-label="出口 IP 类型"
      placeholder="IP 类型 · 自动识别"
      className="rl-ip-type"
      value={selected === 'unknown' ? undefined : selected}
      disabled={disabled}
      options={[
        { value: 'static', label: ipTypeNames.static },
        { value: 'dynamic', label: ipTypeNames.dynamic },
        ...(manual ? [{ value: 'auto', label: '恢复自动识别' }] : []),
      ]}
      labelRender={({ label }) => (
        <span className="rl-type-preview">
          {selected === 'static' ? <PushpinOutlined aria-hidden /> : <SwapOutlined aria-hidden />}
          <span>{label}</span>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {manual ? '手动' : '自动'}
          </Typography.Text>
        </span>
      )}
      onSelect={(choice) => onChange(choice === 'auto' ? undefined : choice)}
    />
  );
}

export default function IPTypeTag({ type }: { type?: IPType }) {
  if (!type) return null;
  if (type === 'unknown')
    return (
      <Tag title="无法从代理配置判断出口是否固定，请向服务商确认。">{ipTypeNames.unknown}</Tag>
    );
  const fixed = type === 'static';
  return (
    <Tag
      color={fixed ? 'blue' : 'orange'}
      icon={fixed ? <PushpinOutlined aria-hidden /> : <SwapOutlined aria-hidden />}
      title={
        fixed
          ? '按固定出口管理，可在编辑节点中修改'
          : '出口 IP 可能随请求或会话变化，可在编辑节点中修改'
      }
    >
      {ipTypeNames[type]}
    </Tag>
  );
}
