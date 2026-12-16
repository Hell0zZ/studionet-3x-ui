import { Select, type SelectProps } from 'antd';
import { countries, countryName } from './countries';

// country-flag-icons, 3x2. The notice ships in public/country-flag-icons-LICENSE.txt.
const flags = import.meta.glob<string>('./flags/*.svg', {
  eager: true,
  query: '?url',
  import: 'default',
});

export function CountryLabel({ code }: { code: string }) {
  const src = flags[`./flags/${code}.svg`];
  return (
    <span className="rl-country-label">
      {src && (
        <img
          className="rl-country-flag"
          data-country={code}
          src={src}
          width={21}
          height={14}
          alt=""
          draggable={false}
        />
      )}
      {countryName(code)}
    </span>
  );
}

// Keep option labels as text for built-in search by country name or ISO code.
export default function CountrySelect(props: SelectProps<string>) {
  return (
    <Select
      {...props}
      placeholder="请选择出口国家"
      options={countries}
      showSearch={{ optionFilterProp: 'label' }}
      optionRender={({ data }) => <CountryLabel code={data.value} />}
      labelRender={({ value }) => <CountryLabel code={String(value)} />}
    />
  );
}
