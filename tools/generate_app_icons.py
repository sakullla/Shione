"""Generate Shione's Precision Tide bitmap icons offline using Python's stdlib.

Outputs matching web/public/assets/mark.svg (Shione Precision Tide palette:
#0a7b9a -> #0284c7 -> #14b8a6 with three white wave crests):
  - web/public/assets/mark.png        (64x64 RGBA rounded mark)
  - web/public/assets/touch-icon.png  (180x180 RGB opaque Apple touch icon)
  - web/public/assets/favicon.ico     (16/32/48px RGBA PNG-in-ICO bundle)
"""

from __future__ import annotations

import math
import struct
import zlib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
OUT_DIR = ROOT / "web" / "public" / "assets"

VIEWBOX = 48.0
CORNER_RADIUS = 14.0
STROKE_HALF_WIDTH = 3.4 / 2.0

# Exact linearGradient stops from web/public/assets/mark.svg.
GRADIENT_STOPS: list[tuple[float, tuple[float, float, float]]] = [
    (0.00, (10.0, 123.0, 154.0)),   # #0a7b9a
    (0.55, (2.0, 132.0, 199.0)),    # #0284c7
    (1.00, (20.0, 184.0, 166.0)),   # #14b8a6
]

# Exact cubic Bezier wave crests from web/public/assets/mark.svg:
#   M8 20c6 0 8-10 15-10s9 10 17 10   (opacity 0.58)
#   M8 27c7 0 8-11 15-11s10 11 17 11  (opacity 0.82)
#   M8 34c7 0 9-10 15-10s10 10 17 10  (opacity 1.00)
WAVE_SPECS: list[tuple[float, list[tuple[tuple[float, float], ...]]]] = [
    (
        0.58,
        [
            ((8.0, 20.0), (14.0, 20.0), (16.0, 10.0), (23.0, 10.0)),
            ((23.0, 10.0), (30.0, 10.0), (32.0, 20.0), (40.0, 20.0)),
        ],
    ),
    (
        0.82,
        [
            ((8.0, 27.0), (15.0, 27.0), (16.0, 16.0), (23.0, 16.0)),
            ((23.0, 16.0), (30.0, 16.0), (33.0, 27.0), (40.0, 27.0)),
        ],
    ),
    (
        1.00,
        [
            ((8.0, 34.0), (15.0, 34.0), (17.0, 24.0), (23.0, 24.0)),
            ((23.0, 24.0), (29.0, 24.0), (33.0, 34.0), (40.0, 34.0)),
        ],
    ),
]


def _clamp(value: float, low: float, high: float) -> float:
    if value < low:
        return low
    if value > high:
        return high
    return value


def _sample_cubic(
    p0: tuple[float, float],
    p1: tuple[float, float],
    p2: tuple[float, float],
    p3: tuple[float, float],
    steps: int = 48,
) -> list[tuple[float, float]]:
    pts: list[tuple[float, float]] = []
    for i in range(steps + 1):
        t = i / steps
        u = 1.0 - t
        uu = u * u
        tt = t * t
        x = (
            uu * u * p0[0]
            + 3.0 * uu * t * p1[0]
            + 3.0 * u * tt * p2[0]
            + tt * t * p3[0]
        )
        y = (
            uu * u * p0[1]
            + 3.0 * uu * t * p1[1]
            + 3.0 * u * tt * p2[1]
            + tt * t * p3[1]
        )
        pts.append((x, y))
    return pts


def _precompute_waves() -> list[tuple[float, float, float, list[tuple[float, float, float, float, float]]]]:
    """Flatten each wave path into line segments with a vertical bounding box."""
    prepared = []
    for opacity, cubics in WAVE_SPECS:
        points: list[tuple[float, float]] = []
        for idx, (p0, p1, p2, p3) in enumerate(cubics):
            sampled = _sample_cubic(p0, p1, p2, p3)
            points.extend(sampled if idx == 0 else sampled[1:])
        segments: list[tuple[float, float, float, float, float]] = []
        min_y = min(p[1] for p in points)
        max_y = max(p[1] for p in points)
        for (ax, ay), (bx, by) in zip(points, points[1:]):
            dx = bx - ax
            dy = by - ay
            len_sq = dx * dx + dy * dy
            if len_sq > 0.0:
                segments.append((ax, ay, dx, dy, len_sq))
        prepared.append((opacity, min_y, max_y, segments))
    return prepared


WAVES = _precompute_waves()


def _gradient_color(t: float) -> tuple[float, float, float]:
    t = _clamp(t, 0.0, 1.0)
    for (t0, c0), (t1, c1) in zip(GRADIENT_STOPS, GRADIENT_STOPS[1:]):
        if t <= t1:
            local = (t - t0) / (t1 - t0) if t1 > t0 else 0.0
            return (
                c0[0] + (c1[0] - c0[0]) * local,
                c0[1] + (c1[1] - c0[1]) * local,
                c0[2] + (c1[2] - c0[2]) * local,
            )
    return GRADIENT_STOPS[-1][1]


def _distance_to_segments(
    px: float,
    py: float,
    segments: list[tuple[float, float, float, float, float]],
) -> float:
    best_sq = float("inf")
    for ax, ay, dx, dy, len_sq in segments:
        proj = ((px - ax) * dx + (py - ay) * dy) / len_sq
        if proj < 0.0:
            proj = 0.0
        elif proj > 1.0:
            proj = 1.0
        cx = ax + proj * dx
        cy = ay + proj * dy
        dist_sq = (px - cx) * (px - cx) + (py - cy) * (py - cy)
        if dist_sq < best_sq:
            best_sq = dist_sq
    return math.sqrt(best_sq)


def _render_icon(size: int, *, rounded: bool, rgba: bool) -> bytes:
    """Render an anti-aliased PNG of the Shione Precision Tide mark."""
    px_unit = VIEWBOX / float(size)
    half_box = VIEWBOX * 0.5
    inner_extent = half_box - CORNER_RADIUS
    y_margin = STROKE_HALF_WIDTH + px_unit * 1.5
    rows = bytearray()

    for py in range(size):
        rows.append(0)  # PNG filter type 0 (None)
        vy = (py + 0.5) * px_unit
        active_waves = [
            (opacity, segs)
            for opacity, min_y, max_y, segs in WAVES
            if min_y - y_margin <= vy <= max_y + y_margin
        ]
        for px in range(size):
            vx = (px + 0.5) * px_unit

            if rounded:
                qx = abs(vx - half_box) - inner_extent
                qy = abs(vy - half_box) - inner_extent
                d_bg = (
                    math.hypot(max(qx, 0.0), max(qy, 0.0))
                    + min(max(qx, qy), 0.0)
                    - CORNER_RADIUS
                )
                bg_alpha = _clamp(0.5 - d_bg / px_unit, 0.0, 1.0)
                if bg_alpha <= 0.0:
                    rows.extend((0, 0, 0, 0))
                    continue
            else:
                bg_alpha = 1.0

            r, g, b = _gradient_color((vx + vy) / (2.0 * VIEWBOX))

            for opacity, segs in active_waves:
                dist = _distance_to_segments(vx, vy, segs)
                cov = _clamp(0.5 - (dist - STROKE_HALF_WIDTH) / px_unit, 0.0, 1.0)
                if cov > 0.0:
                    a = cov * opacity
                    inv = 1.0 - a
                    r = r * inv + 255.0 * a
                    g = g * inv + 255.0 * a
                    b = b * inv + 255.0 * a

            ri = int(round(_clamp(r, 0.0, 255.0)))
            gi = int(round(_clamp(g, 0.0, 255.0)))
            bi = int(round(_clamp(b, 0.0, 255.0)))
            if rgba:
                ai = int(round(_clamp(bg_alpha * 255.0, 0.0, 255.0)))
                rows.extend((ri, gi, bi, ai))
            else:
                rows.extend((ri, gi, bi))

    color_type = 6 if rgba else 2
    return _encode_png(size, size, color_type, bytes(rows))


def _png_chunk(chunk_type: bytes, data: bytes) -> bytes:
    crc = zlib.crc32(chunk_type)
    crc = zlib.crc32(data, crc) & 0xFFFFFFFF
    return struct.pack(">I", len(data)) + chunk_type + data + struct.pack(">I", crc)


def _encode_png(width: int, height: int, color_type: int, scanlines: bytes) -> bytes:
    ihdr = struct.pack(">IIBBBBB", width, height, 8, color_type, 0, 0, 0)
    idat = zlib.compress(scanlines, level=9)
    return (
        b"\x89PNG\r\n\x1a\n"
        + _png_chunk(b"IHDR", ihdr)
        + _png_chunk(b"IDAT", idat)
        + _png_chunk(b"IEND", b"")
    )


def _encode_ico(png_images: list[tuple[int, bytes]]) -> bytes:
    header = struct.pack("<HHH", 0, 1, len(png_images))
    offset = 6 + 16 * len(png_images)
    directory = bytearray()
    payload = bytearray()
    for size, png_bytes in png_images:
        dim = 0 if size >= 256 else size
        directory.extend(
            struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(png_bytes), offset)
        )
        payload.extend(png_bytes)
        offset += len(png_bytes)
    return header + bytes(directory) + bytes(payload)


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    (OUT_DIR / "mark.png").write_bytes(_render_icon(64, rounded=True, rgba=True))
    (OUT_DIR / "touch-icon.png").write_bytes(_render_icon(180, rounded=False, rgba=False))
    favicon_entries = [
        (size, _render_icon(size, rounded=True, rgba=True))
        for size in (16, 32, 48)
    ]
    (OUT_DIR / "favicon.ico").write_bytes(_encode_ico(favicon_entries))


if __name__ == "__main__":
    main()
