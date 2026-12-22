/** Kaji's compass rose, drawn after the one on Skyport's Star Gate plaza. */
export function Compass({ className = "" }: { className?: string }) {
  const point = (length: number, half: number) => `M0 0 L${half} ${-half * 1.6} L0 ${-length} Z`;
  const shade = (length: number, half: number) => `M0 0 L${-half} ${-half * 1.6} L0 ${-length} Z`;
  const ring = (count: number, skip: number) =>
    Array.from({ length: count }, (_, i) => i).filter((i) => i % skip !== 0 || skip === 1);
  return (
    <svg viewBox="-500 -500 1000 1000" className={className} aria-hidden="true" fill="none">
      <g stroke="currentColor">
        <circle r="492" strokeOpacity=".35" />
        <circle r="470" strokeOpacity=".6" strokeWidth="1.5" />
        <circle r="420" strokeOpacity=".35" />
        <circle r="300" strokeOpacity=".3" />
        <circle r="96" strokeOpacity=".7" strokeWidth="2" />
        {ring(120, 1).map((i) => (
          <line key={i} y1="-470" y2={i % 10 === 0 ? -442 : -458} strokeOpacity=".5" transform={`rotate(${i * 3})`} />
        ))}
      </g>
      <g fill="currentColor">
        {ring(16, 2).map((i) => (
          <path key={i} d={point(290, 16) + shade(290, 16)} fillOpacity=".22" transform={`rotate(${i * 22.5})`} />
        ))}
        {[45, 135, 225, 315].map((angle) => (
          <g key={angle} transform={`rotate(${angle})`}>
            <path d={point(330, 34)} fillOpacity=".55" />
            <path d={shade(330, 34)} fillOpacity=".25" />
          </g>
        ))}
        {[0, 90, 180, 270].map((angle) => (
          <g key={angle} transform={`rotate(${angle})`}>
            <path d={point(450, 46)} fillOpacity=".95" />
            <path d={shade(450, 46)} fillOpacity=".4" />
            <path d="M0 -434 l7 -11 l-7 -11 l-7 11 Z" />
          </g>
        ))}
      </g>
    </svg>
  );
}
