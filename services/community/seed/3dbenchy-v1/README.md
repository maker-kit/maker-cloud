# 3DBenchy community seed

Daniel Norée designed the original 3DBenchy model. The [official license](https://www.3dbenchy.com/license/) is CC0 1.0 Universal.

From the Community service directory, download the immutable single-part STL and run the seed validator:

```sh
mkdir -p /tmp/3dbenchy
curl -fL 'https://raw.githubusercontent.com/CreativeTools/3DBenchy/b542785f9642ab39db8a778a0ccc934b3ebd829a/Single-part/3DBenchy.stl' \
  -o /tmp/3dbenchy/3DBenchy.stl
python3 seed/3dbenchy-v1/prepare.py /tmp/3dbenchy
COMMUNITY_SEED_3D_MANIFEST=seed/3dbenchy-v1/manifest.json \
COMMUNITY_SEED_3D_ASSET_ROOT=/tmp/3dbenchy \
COMMUNITY_SEED_DRY_RUN=1 go run ./cmd/community-seed
```

The unchanged original STL is 11,285,384 bytes and has SHA-256
`6ab57f1c3f8e86bc3cbd302c6fa6270acf06277c6335454e922419c25d42e97e`.
The Community entry uses its provenance link for the original STL and carries
the derived GLB and mesh render as the two Studio artifacts. The GLB is
approximately 60.001 mm long, 31.004 mm wide, and 48 mm high.
