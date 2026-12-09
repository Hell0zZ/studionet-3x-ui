export const countries = [
  { value: 'US', label: '美国 · US' },
  { value: 'ID', label: '印度尼西亚 · ID' },
  { value: 'GB', label: '英国 · GB' },
  { value: 'VN', label: '越南 · VN' },
  { value: 'TH', label: '泰国 · TH' },
  { value: 'MY', label: '马来西亚 · MY' },
  { value: 'PH', label: '菲律宾 · PH' },
  { value: 'ES', label: '西班牙 · ES' },
  { value: 'MX', label: '墨西哥 · MX' },
  { value: 'DE', label: '德国 · DE' },
  { value: 'FR', label: '法国 · FR' },
  { value: 'IT', label: '意大利 · IT' },
  { value: 'BR', label: '巴西 · BR' },
  { value: 'JP', label: '日本 · JP' },
  { value: 'SG', label: '新加坡 · SG' },
  { value: 'AT', label: '奥地利 · AT' },
  { value: 'BE', label: '比利时 · BE' },
  { value: 'NL', label: '荷兰 · NL' },
  { value: 'PL', label: '波兰 · PL' },
  { value: 'PT', label: '葡萄牙 · PT' },
];
export const countryName = (code: string) =>
  countries.find((c) => c.value === code)?.label || code || '待选择';
