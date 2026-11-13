# Curated 3D assets v1

This pack describes 12 redistributable GLB source assets from the Khronos glTF Sample Assets repository. Every entry records the original model page, direct model and cover sources, creators, license URL, byte sizes, decoded cover dimensions, and SHA-256 digests.

These entries are reusable source models (`support=asset`), not native editable Studio projects (`support=editable`). Importing one does not imply that its meshes, materials, animation, or scene graph can be losslessly edited by Cavo.

Only CC0-1.0 and CC-BY-4.0 assets are included. Candidates carrying BY-NC, SCEA, Stanford Graphics, or separate brand marks were excluded. Original GLB files and JPEG/PNG covers are uploaded unchanged. The two animated GIF covers are converted to first-frame PNG files and that modification is recorded per item.

The binary files intentionally stay outside Git. Download the exact `model_source_url` and `thumbnail_source_url` values from `manifest.json` into a local asset directory, convert the two GIF covers as recorded, then validate and import with:

```sh
COMMUNITY_SEED_3D_MANIFEST=seed/curated-3d-v1/manifest.json \
COMMUNITY_SEED_3D_ASSET_ROOT=/path/to/verified/assets \
COMMUNITY_SEED_DRY_RUN=1 \
go run ./cmd/community-seed
```

Live import uses the existing owner-scoped IoT object tickets for both model and cover bytes, then publishes only `cavo-object:` references and verified metadata to Community.
