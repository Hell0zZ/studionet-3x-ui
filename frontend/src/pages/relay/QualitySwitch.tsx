import { Button, Space, Switch, Typography } from 'antd';
import { useCallback, useEffect, useRef, useState } from 'react';
import { HttpUtil } from '@/utils';

export function useQualitySetting() {
  const [enabled, setEnabled] = useState<boolean>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const pending = useRef(false);
  const update = useCallback(async (next?: boolean) => {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    setError('');
    try {
      const response = await HttpUtil.post<{ enabled: boolean }>(
        '/panel/api/xray/relay/iproyal/quality',
        next === undefined ? {} : { enabled: next },
        { silent: true },
      );
      if (!response.success || typeof response.obj?.enabled !== 'boolean') throw new Error();
      setEnabled(response.obj.enabled);
    } catch {
      setError(next === undefined ? '无法读取设置' : '设置未确认');
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }, []);
  // Studio already carries the setting. A legacy response must not override an explicit false.
  const sync = useCallback((value?: boolean) => {
    if (pending.current) return;
    setEnabled((previous) => value ?? previous ?? true);
    if (value != null) setError('');
  }, []);
  return { enabled, busy, error, update, sync };
}

export type QualitySetting = ReturnType<typeof useQualitySetting>;

export default function QualitySwitch({
  setting: { enabled, busy, error, update },
  disabled,
  preview,
}: {
  setting: QualitySetting;
  disabled: boolean;
  preview?: boolean;
}) {
  // The create form only mounts this control for a recognized IPRoyal session.
  useEffect(() => {
    if (preview && enabled === undefined && !busy && !error) void update();
  }, [preview, enabled, busy, error, update]);
  return (
    <Space size={6} wrap>
      <Switch
        size="small"
        aria-label="自动查 IP 质量"
        checked={enabled === true}
        loading={busy}
        disabled={disabled || busy || enabled === undefined}
        onChange={update}
      />
      <Typography.Text>自动查 IP 质量</Typography.Text>
      {error && (
        <Button size="small" type="link" disabled={disabled || busy} onClick={() => update()}>
          {error}，重试
        </Button>
      )}
    </Space>
  );
}
