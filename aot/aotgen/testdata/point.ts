interface Point {
  x: number;
  y: number;
}

function scale(p: Point, scale: number): number {
  return p.x * scale;
}
