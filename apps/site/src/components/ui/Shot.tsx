/** A product image in two widths, made by scripts/shots.sh. */
export interface ShotSource {
  small: string;
  large: string;
  width: number;
  height: number;
}

interface ShotProps {
  source: ShotSource;
  alt: string;
  /** The width the image is shown at, as in the `sizes` attribute. */
  sizes: string;
  eager?: boolean;
  className?: string;
}

export function Shot({ source, alt, sizes, eager = false, className = "" }: ShotProps) {
  return (
    <img
      src={source.large}
      srcSet={`${source.small} ${Math.round(source.width / 2)}w, ${source.large} ${source.width}w`}
      sizes={sizes}
      width={source.width}
      height={source.height}
      alt={alt}
      loading={eager ? "eager" : "lazy"}
      fetchPriority={eager ? "high" : undefined}
      decoding="async"
      className={`h-auto w-full ${className}`}
    />
  );
}
