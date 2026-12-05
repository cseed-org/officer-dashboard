/**
 * A small count pill: red for what needs attention, grey for what is only still to do. The
 * number is shown; screen readers hear the words instead (`label`), so "2" reads as
 * "2 need attention" wherever the pill is, including inside a link or a toggle's name.
 */
export function CountBadge({ count, tone, label }: { count: number; tone: 'alert' | 'quiet'; label: string }) {
  if (!count) return null;
  return (
    <span class={`count-badge count-badge--${tone}`} data-count-badge={tone}>
      <span aria-hidden="true">{count}</span>
      <span class="visually-hidden">{label}</span>
    </span>
  );
}
