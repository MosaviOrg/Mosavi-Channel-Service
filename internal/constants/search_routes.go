package constants

// RouteInternalSearch / RouteInternalSearchChannels API-025/038 migration:
// Mosavi-Api-Service front /v1/search(/channels) calls this service to fetch "search for channels not yet joined" data
// (GET /internal/v1/search(/channels)?pubkey=...&keyword=..., private network only, unencrypted).
const RouteInternalSearch = "/search"
const RouteInternalSearchChannels = "/search/channels"
