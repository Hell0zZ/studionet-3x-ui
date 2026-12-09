export function relayMenuStyle(dark: boolean, selected: boolean) {
  const accent = dark ? '#ffca62' : '#914a00';
  return {
    color: accent,
    fontWeight: 600,
    backgroundColor: selected ? 'rgba(243, 163, 30, 0.16)' : undefined,
    boxShadow: selected ? `inset 3px 0 ${accent}` : undefined,
  };
}
