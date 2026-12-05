export function ReportSparkline({ values, className }: { values: string[]; className: string }) {
  if (values.length < 2) return <div className="h-8" />
  const nums = values.map(Number)
  // the trend is the point, so the line spans its own range; zero joins only when crossed
  const crosses = Math.min(...nums) < 0 && Math.max(...nums) > 0
  const min = Math.min(...nums)
  const max = Math.max(...nums)
  const span = max - min
  const y = (v: number) => (span === 0 ? 16 : 30 - ((v - min) / span) * 28)
  const points = nums.map((v, i) => `${(i / (nums.length - 1)) * 100},${y(v)}`).join(' ')
  const zero = y(0)
  return (
    <svg viewBox="0 0 100 32" preserveAspectRatio="none" className={`h-8 w-full ${className}`} aria-hidden="true">
      {crosses ? <line x1="0" x2="100" y1={zero} y2={zero} className="stroke-border" strokeWidth="1" vectorEffect="non-scaling-stroke" /> : null}
      <polyline points={points} fill="none" stroke="currentColor" strokeWidth="2" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}
