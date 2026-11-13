# maker-cloud Shop catalog

Shop is a separate read-only domain because User, IoT, and Community do not own product catalog semantics. The MVP deliberately stays small: a validated JSON catalog, HTTP list/detail, and matching MCP tools. It has no database, cart, payment, order, inventory, authentication, or vendor integration.

The ten records are explicitly demo-only. Product names, descriptions, specs, and CNY prices are interface fixtures and do not claim to describe or sell the equipment shown in the photographs. Every image is referenced from Wikimedia Commons and carries its creator, file page, SPDX-style license ID, and license URL in the product response; no unlicensed manufacturer image is bundled.

Endpoints:

- `GET /healthz`
- `GET /v1/products?category=module&limit=20&offset=0`
- `GET /v1/products/{id}`
- Streamable HTTP MCP `/mcp`: `product.list`, `product.get`
