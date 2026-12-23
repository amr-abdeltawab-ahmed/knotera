/** A trefoil knot drawn as a cord, with correct over and under crossings. */
export function Knot({ className, segments = 240, cord, gap, flecks }: {
  className?: string
  segments?: number
  cord: string
  gap: string // the colour behind the knot, which separates crossing strands
  flecks?: string
}) {
  const point = (i: number) => {
    const t = (i / segments) * 2 * Math.PI
    return {
      x: Math.sin(t) + 2 * Math.sin(2 * t),
      y: 2 * Math.cos(2 * t) - Math.cos(t),
      z: -Math.sin(3 * t),
    }
  }
  const pieces = Array.from({ length: segments }, (_, i) => {
    const line = (reach: number) => {
      const [a, b] = [point(i - reach), point(i + reach)]
      return `M${a.x} ${a.y}L${b.x} ${b.y}`
    }
    // The cord reaches further than the gap, so neighbouring pieces join without seams.
    const piece = [
      { z: point(i).z, key: `${i}`, paths: [
        <path key="gap" d={line(1)} stroke={gap} strokeWidth={0.92} />,
        <path key="cord" d={line(1.9)} stroke={cord} strokeWidth={0.6} />,
      ] },
    ]
    if (flecks && i % 6 === 0) {
      // Flecks cross the cord diagonally, like rope strands, and lie on top of nearby pieces.
      const [a, m, b] = [point(i - 1), point(i), point(i + 1)]
      const length = Math.hypot(b.x - a.x, b.y - a.y)
      const [dx, dy] = [(b.x - a.x) / length, (b.y - a.y) / length]
      const [ex, ey] = [0.13 * dx + 0.17 * dy, 0.13 * dy - 0.17 * dx]
      piece.push({ z: m.z + 0.3, key: `${i}f`, paths: [
        <path key="fleck" d={`M${m.x - ex} ${m.y - ey}L${m.x + ex} ${m.y + ey}`} stroke={flecks} strokeWidth={0.09} strokeLinecap="round" />,
      ] })
    }
    return piece
  }).flat().sort((a, b) => a.z - b.z)

  return (
    <svg className={className} viewBox="-3.2 -2.7 6.4 6.3" fill="none" aria-hidden>
      {pieces.map((p) => <g key={p.key}>{p.paths}</g>)}
    </svg>
  )
}

export function Logo() {
  return (
    <span className="flex items-center gap-2 text-lg font-bold tracking-tight">
      <Knot className="size-7" segments={72} cord="var(--color-petrol)" gap="white" />
      Knotera
    </span>
  )
}
