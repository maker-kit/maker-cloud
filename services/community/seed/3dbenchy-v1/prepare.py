"""Prepare a GLB and neutral cover from the verified single-part STL."""
import hashlib
import json
import math
from pathlib import Path
import struct
import sys
import zlib

root = Path(sys.argv[1])
source = (root / "3DBenchy.stl").read_bytes()
source_hash = "6ab57f1c3f8e86bc3cbd302c6fa6270acf06277c6335454e922419c25d42e97e"
if hashlib.sha256(source).hexdigest() != source_hash:
    raise ValueError("unexpected original STL SHA-256")
triangles = list(struct.iter_unpack("<12fH", source[84:]))
if len(triangles) != struct.unpack_from("<I", source, 80)[0]:
    raise ValueError("STL face count does not match its header")

def mesh_point(x, y, z):
    return x / 1000, z / 1000, -y / 1000

def f32(value):
    return struct.unpack("<f", struct.pack("<f", value))[0]

def is_degenerate(triangle):
    # SDK loads float32 meters and converts the coordinates back to millimeters.
    points = [
        tuple(f32(f32(component / 1000) * 1000) for component in triangle[i:i + 3])
        for i in (3, 6, 9)
    ]
    a, b, c = points
    ab = [end - start for start, end in zip(a, b)]
    ac = [end - start for start, end in zip(a, c)]
    return all(ab[i] * ac[j] == ab[j] * ac[i] for i, j in ((0, 1), (1, 2), (2, 0)))

vertices = []
normals = []
removed_faces = 0
for triangle in triangles:
    if is_degenerate(triangle):
        removed_faces += 1
        continue
    x, y, z = triangle[:3]
    length = math.hypot(x, y, z) or 1
    normal = (x / length, z / length, -y / length)
    for offset in (3, 6, 9):
        vertices.append(mesh_point(*triangle[offset:offset + 3]))
        normals.append(normal)

def pack_vectors(vectors):
    output = bytearray(12 * len(vectors))
    for i, vector in enumerate(vectors):
        struct.pack_into("<3f", output, i * 12, *vector)
    return output

positions = pack_vectors(vertices)
bounds = list(zip(*struct.iter_unpack("<3f", positions)))
lower, upper = list(map(min, bounds)), list(map(max, bounds))
binary = positions + pack_vectors(normals)
accessor = {"componentType": 5126, "count": len(vertices), "type": "VEC3"}
document = {
    "asset": {"version": "2.0", "copyright": "Daniel Norée, CC0-1.0"},
    "scene": 0,
    "scenes": [{"nodes": [0]}],
    "nodes": [{"mesh": 0, "name": "3DBenchy"}],
    "meshes": [{"primitives": [{"attributes": {"POSITION": 0, "NORMAL": 1}}]}],
    "buffers": [{"byteLength": len(binary)}],
    "bufferViews": [
        {"buffer": 0, "byteOffset": offset, "byteLength": len(positions), "target": 34962}
        for offset in (0, len(positions))
    ],
    "accessors": [
        dict(accessor, bufferView=0, min=lower, max=upper),
        dict(accessor, bufferView=1),
    ],
}
content = json.dumps(document, separators=(",", ":")).encode()
content += b" " * (-len(content) % 4)
glb = (
    struct.pack("<4sII", b"glTF", 2, 28 + len(content) + len(binary))
    + struct.pack("<I4s", len(content), b"JSON") + content
    + struct.pack("<I4s", len(binary), b"BIN\0") + binary
)
(root / "3DBenchy.glb").write_bytes(glb)
print("Removed zero-area faces:", removed_faces)
print("GLB bounds (m)", lower, upper)

# Orthographic projection and depth-tested flat shading of the original faces.
width, height = 640, 480
screen_scale = 9
center_z = (lower[1] + upper[1]) * 500

def project(x, y, z):
    horizontal = 0.84 * x - 0.54 * y
    depth = 0.54 * x + 0.84 * y
    return (
        width / 2 + screen_scale * horizontal,
        height / 2 - screen_scale * (0.9 * (z - center_z) - 0.436 * depth),
        0.9 * depth + 0.436 * z,
    )

pixels = bytearray()
for row in range(height):
    shade = 246 - row * 12 // height
    pixels.extend(bytes((shade, shade + 1, shade + 2)) * width)
depth_buffer = [float("-inf")] * (width * height)
for face in triangles:
    a, b, c = [project(*face[i:i + 3]) for i in (3, 6, 9)]
    ax, ay, az = a
    bx, by, bz = b
    cx, cy, cz = c
    cross = (by - cy) * (ax - cx) + (cx - bx) * (ay - cy)
    if abs(cross) < 1e-9:
        continue
    diffuse = max(0, -0.2 * face[0] + 0.55 * face[1] + 0.81 * face[2])
    shade = int(min(217, 99 + 115 * diffuse))
    rgb = bytes((shade, shade + 4, shade + 8))
    for y in range(max(0, math.floor(min(ay, by, cy))), min(height, math.ceil(max(ay, by, cy)))):
        for x in range(max(0, math.floor(min(ax, bx, cx))), min(width, math.ceil(max(ax, bx, cx)))):
            px, py = x + 0.5 - cx, y + 0.5 - cy
            u = ((by - cy) * px + (cx - bx) * py) / cross
            v = ((cy - ay) * px + (ax - cx) * py) / cross
            w = 1 - u - v
            if min(u, v, w) < 0:
                continue
            index = y * width + x
            depth = u * az + v * bz + w * cz
            if depth > depth_buffer[index]:
                depth_buffer[index] = depth
                pixels[index * 3:index * 3 + 3] = rgb

def png_chunk(kind, data):
    return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

rows = b"".join(b"\0" + pixels[i:i + width * 3] for i in range(0, len(pixels), width * 3))
png = (
    b"\x89PNG\r\n\x1a\n"
    + png_chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0))
    + png_chunk(b"IDAT", zlib.compress(rows, 9))
    + png_chunk(b"IEND", b"")
)
(root / "3DBenchy.png").write_bytes(png)
for path in (root / "3DBenchy.glb", root / "3DBenchy.png"):
    body = path.read_bytes()
    print(path.name, len(body), hashlib.sha256(body).hexdigest())
