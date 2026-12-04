// One look for every report's axes and grid lines; recharts paints its own tick
// colour over the container's class, so the tick fill is set on the axis itself.
export const AXIS_TICK = { fill: 'var(--muted-foreground)' }
export const GRID = { vertical: false, strokeDasharray: '2 5', strokeOpacity: 0.65 } as const
