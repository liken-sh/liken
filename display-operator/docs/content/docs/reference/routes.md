---
title: Routes
weight: 55
toc: true
---

<!-- Generated from content/docs/reference/openapi.json by apiref. Do not edit. -->

# Routes

These are the routes that `display-api` serves, generated from the
OpenAPI document that `display-api` builds from its own router and
serves at `/v1/display/openapi.json`.

[The screen over HTTP](/docs/reference/api/) explains what the API is
for, how it chooses a format, how to ask for a region or a span of
time, who may look at a screen, and what each error means.

`display-api`, version `dev`, described in OpenAPI 3.1.1.

The screen of every Display in this cluster, as one frame, a clip, or a stream.

The path names the Display. The extension or Accept header selects the format. The query can select a region and time range with W3C Media Fragments 1.0 syntax. The API stores no capture. The manual is at https://liken.sh/display/docs/reference/api/.

## `GET` `/v1/display` {data-method=GET}

The discovery document

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `application/json` | object | The routes this API serves, as RFC 6570 templates. |
| 304 | none | | The document has not changed since the entity tag the client holds. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Cache-Control` | 200 | no-cache. A document is revalidated against its entity tag. |
| `ETag` | 200 | The build this document came from. |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |

## `HEAD` `/v1/display` {data-method=HEAD}

The discovery document

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `application/json` | object | The routes this API serves, as RFC 6570 templates. |
| 304 | none | | The document has not changed since the entity tag the client holds. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Cache-Control` | 200 | no-cache. A document is revalidated against its entity tag. |
| `ETag` | 200 | The build this document came from. |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |

## `OPTIONS` `/v1/display` {data-method=OPTIONS}

The methods this route allows

**Answers**

| Status | Description |
| --- | --- |
| 204 | The methods are in the Allow field (RFC 9110 section 10.2.1). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Allow` | 204 | The methods this route allows. |

## `GET` `/v1/display/displays/{name}` {data-method=GET}

The screen's size, scale, refresh and formats

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `application/json` | object | The size, scale, refresh, formats, and clip codecs of one screen, read from the node. If the compositor is not serving or this API cannot reach the node, the response still includes the name, node, and mode from the Display object. The compositor or sidecar field identifies the failure, and the response omits the other fields. |
| 304 | none | | The document has not changed since the entity tag the client holds. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Cache-Control` | 200 | no-cache. A document is revalidated against its entity tag. |
| `ETag` | 200 | The build this document came from. |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |

## `HEAD` `/v1/display/displays/{name}` {data-method=HEAD}

The screen's size, scale, refresh and formats

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `application/json` | object | The size, scale, refresh, formats, and clip codecs of one screen, read from the node. If the compositor is not serving or this API cannot reach the node, the response still includes the name, node, and mode from the Display object. The compositor or sidecar field identifies the failure, and the response omits the other fields. |
| 304 | none | | The document has not changed since the entity tag the client holds. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Cache-Control` | 200 | no-cache. A document is revalidated against its entity tag. |
| `ETag` | 200 | The build this document came from. |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |

## `OPTIONS` `/v1/display/displays/{name}` {data-method=OPTIONS}

The methods this route allows

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |

**Answers**

| Status | Description |
| --- | --- |
| 204 | The methods are in the Allow field (RFC 9110 section 10.2.1). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Allow` | 204 | The methods this route allows. |

## `GET` `/v1/display/displays/{name}/screen` {data-method=GET}

The screen, in the format chosen by Accept

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `image/jpeg` | string (binary) | The screen in the type Accept selected, image/png by default. |
| 200 | `image/png` | string (binary) | The screen in the type Accept selected, image/png by default. |
| 200 | `multipart/x-mixed-replace` | string (binary) | The screen in the type Accept selected, image/png by default. |
| 200 | `video/mp4` | string (binary) | The screen in the type Accept selected, image/png by default. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Content-Location` | 200 | The absolute path of the extension form served (RFC 9110 section 8.7). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `HEAD` `/v1/display/displays/{name}/screen` {data-method=HEAD}

The screen, in the format chosen by Accept

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `image/jpeg` | string (binary) | The screen in the type Accept selected, image/png by default. |
| 200 | `image/png` | string (binary) | The screen in the type Accept selected, image/png by default. |
| 200 | `multipart/x-mixed-replace` | string (binary) | The screen in the type Accept selected, image/png by default. |
| 200 | `video/mp4` | string (binary) | The screen in the type Accept selected, image/png by default. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Content-Location` | 200 | The absolute path of the extension form served (RFC 9110 section 8.7). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `OPTIONS` `/v1/display/displays/{name}/screen` {data-method=OPTIONS}

The methods this route allows

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Description |
| --- | --- |
| 204 | The methods are in the Allow field (RFC 9110 section 10.2.1). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Allow` | 204 | The methods this route allows. |

## `GET` `/v1/display/displays/{name}/screen.jpg` {data-method=GET}

One frame of the screen as JPEG

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `image/jpeg` | string (binary) | One frame of the screen, encoded as JPEG. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `HEAD` `/v1/display/displays/{name}/screen.jpg` {data-method=HEAD}

One frame of the screen as JPEG

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `image/jpeg` | string (binary) | One frame of the screen, encoded as JPEG. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `OPTIONS` `/v1/display/displays/{name}/screen.jpg` {data-method=OPTIONS}

The methods this route allows

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Description |
| --- | --- |
| 204 | The methods are in the Allow field (RFC 9110 section 10.2.1). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Allow` | 204 | The methods this route allows. |

## `GET` `/v1/display/displays/{name}/screen.mjpeg` {data-method=GET}

A stream of the screen, one JPEG per frame

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `multipart/x-mixed-replace` | string (binary) | A stream of the screen with one image/jpeg part per frame. The stream ends at the t= end or when the client closes the connection. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `HEAD` `/v1/display/displays/{name}/screen.mjpeg` {data-method=HEAD}

A stream of the screen, one JPEG per frame

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `multipart/x-mixed-replace` | string (binary) | A stream of the screen with one image/jpeg part per frame. The stream ends at the t= end or when the client closes the connection. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `OPTIONS` `/v1/display/displays/{name}/screen.mjpeg` {data-method=OPTIONS}

The methods this route allows

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |
| `quality` | query | no | integer | JPEG quality from 1 to 100, 85 by default. |

**Answers**

| Status | Description |
| --- | --- |
| 204 | The methods are in the Allow field (RFC 9110 section 10.2.1). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Allow` | 204 | The methods this route allows. |

## `GET` `/v1/display/displays/{name}/screen.mp4` {data-method=GET}

A clip of the screen as H.264 in fragmented MP4

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `video/mp4` | string (binary) | A clip of the screen in H.264 fragmented MP4. The clip ends at the t= end or when the client closes the connection. The Content-Type carries the RFC 6381 codecs parameter: avc1.640029 for High profile level 4.1 up to 1920x1080 at 60 fps, and avc1.640033 for level 5.1 above that. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `HEAD` `/v1/display/displays/{name}/screen.mp4` {data-method=HEAD}

A clip of the screen as H.264 in fragmented MP4

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `video/mp4` | string (binary) | A clip of the screen in H.264 fragmented MP4. The clip ends at the t= end or when the client closes the connection. The Content-Type carries the RFC 6381 codecs parameter: avc1.640029 for High profile level 4.1 up to 1920x1080 at 60 fps, and avc1.640033 for level 5.1 above that. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `OPTIONS` `/v1/display/displays/{name}/screen.mp4` {data-method=OPTIONS}

The methods this route allows

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |
| `framerate` | query | no | integer | Frames per second of a clip or a stream, 15 by default, at most the output's refresh. |

**Answers**

| Status | Description |
| --- | --- |
| 204 | The methods are in the Allow field (RFC 9110 section 10.2.1). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Allow` | 204 | The methods this route allows. |

## `GET` `/v1/display/displays/{name}/screen.png` {data-method=GET}

One frame of the screen as PNG

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `image/png` | string (binary) | One frame of the screen, encoded as PNG. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `HEAD` `/v1/display/displays/{name}/screen.png` {data-method=HEAD}

One frame of the screen as PNG

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `image/png` | string (binary) | One frame of the screen, encoded as PNG. |
| 400 | `application/problem+json` | [Problem](#problem) | A query the grammar refuses. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 403 | `application/problem+json` | [Problem](#problem) | The SubjectAccessReview refused the subject. |
| 404 | `application/problem+json` | [Problem](#problem) | No Display of that name. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |
| 409 | `application/problem+json` | [Problem](#problem) | The screen has no panel on its connector (away). A retry does not help until the monitor is connected. |
| 500 | `application/problem+json` | [Problem](#problem) | The compositor denied the capture (capture-denied), or the encoder wrote no picture (encoder-failed). |
| 502 | `application/problem+json` | [Problem](#problem) | The display-capture pod responded with something that is not HTTP or not a problem document. |
| 503 | `application/problem+json` | [Problem](#problem) | The screen has no node (no-node), the compositor is not serving it (compositor-down), the output is already being captured (capture-busy), or the display-capture pod is absent, not ready, or refused the connection (upstream-failed). |
| 504 | `application/problem+json` | [Problem](#problem) | The display-capture pod sent no headers within the header timeout. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Accept-Ranges` | 200 | none. The bytes of a capture differ on each request, so a byte range has no meaning (RFC 9110 section 14.3). |
| `Cache-Control` | 200 | no-store. A capture is never stored (RFC 9111 section 5.2.2.5). |
| `Content-Disposition` | 200 | inline, with the file name a browser save gets (RFC 6266 section 4). |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |
| `X-Content-Type-Options` | 200 | nosniff. A browser uses the Content-Type and does not guess a type from the bytes (Fetch Standard section 3.6). |

## `OPTIONS` `/v1/display/displays/{name}/screen.png` {data-method=OPTIONS}

The methods this route allows

**Parameters**

| Parameter | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `name` | path | yes | string | The name of the Display. |
| `t` | query | no | string | A W3C Media Fragments 1.0 time range in NPT. Zero is the instant the capture server accepts the request. t=5,7 discards five seconds and then records two. |
| `xywh` | query | no | string | A W3C Media Fragments 1.0 frame region. Use pixel: by default or percent: to express the values as percentages. Pixel values use the frame's physical pixels. |
| `width` | query | no | integer | Scale the region down to this width, keeping the aspect. A value above the source is refused. |
| `height` | query | no | integer | Scale the region down to this height, keeping the aspect. Given together with width it is refused. |

**Answers**

| Status | Description |
| --- | --- |
| 204 | The methods are in the Allow field (RFC 9110 section 10.2.1). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Allow` | 204 | The methods this route allows. |

## `GET` `/v1/display/openapi.json` {data-method=GET}

The OpenAPI 3.1 description of this API

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `application/openapi+json` | object | This document. |
| 304 | none | | The document has not changed since the entity tag the client holds. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Cache-Control` | 200 | no-cache. A document is revalidated against its entity tag. |
| `ETag` | 200 | The build this document came from. |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |

## `HEAD` `/v1/display/openapi.json` {data-method=HEAD}

The OpenAPI 3.1 description of this API

**Answers**

| Status | Media type | Schema | Description |
| --- | --- | --- | --- |
| 200 | `application/openapi+json` | object | This document. |
| 304 | none | | The document has not changed since the entity tag the client holds. |
| 401 | `application/problem+json` | [Problem](#problem) | No client certificate and no token, or a token the TokenReview refused. |
| 405 | `application/problem+json` | [Problem](#problem) | A method other than GET, HEAD and OPTIONS. |
| 406 | `application/problem+json` | [Problem](#problem) | The Accept field excludes every form this route serves. |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Cache-Control` | 200 | no-cache. A document is revalidated against its entity tag. |
| `ETag` | 200 | The build this document came from. |
| `Link` | 200 | The service-desc, service-doc and describedby relations (RFC 8288). |
| `Vary` | 200 | Accept. The response was subject to negotiation (RFC 9110 section 12.5.5). |

## `OPTIONS` `/v1/display/openapi.json` {data-method=OPTIONS}

The methods this route allows

**Answers**

| Status | Description |
| --- | --- |
| 204 | The methods are in the Allow field (RFC 9110 section 10.2.1). |

**Headers**

| Header | Status | Description |
| --- | --- | --- |
| `Allow` | 204 | The methods this route allows. |

## Schemas

### Problem

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="problem--acceptable"></span>`acceptable` | \[\][object](#problemacceptable) | no |  |
| <span id="problem--detail"></span>`detail` | string | no |  |
| <span id="problem--instance"></span>`instance` | string | yes |  |
| <span id="problem--status"></span>`status` | integer | yes |  |
| <span id="problem--title"></span>`title` | string | yes |  |
| <span id="problem--type"></span>`type` | string (uri) | yes | One of: `about:blank`, `https://liken.sh/problems/no-node`, `https://liken.sh/problems/not-acceptable`, `https://liken.sh/problems/capture-busy`, `https://liken.sh/problems/upstream-failed`, `https://liken.sh/problems/away`, `https://liken.sh/display/problems/capture-denied`, `https://liken.sh/display/problems/compositor-down`, `https://liken.sh/display/problems/encoder-failed`. |

#### Problem.acceptable[]

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="problemacceptable--href"></span>`href` | string | no |  |
| <span id="problemacceptable--type"></span>`type` | string | no |  |

## Security

Every route requires `mutualTLS`, or `bearer`, unless its own section states otherwise.

| Scheme | Type | Description |
| --- | --- | --- |
| `bearer` | HTTP bearer, JWT | A Kubernetes ServiceAccount token whose audience is display-api, for a caller with no certificate. The API sends it to the API server in a TokenReview. |
| `mutualTLS` | Mutual TLS | A client certificate from one of these CAs. The cluster's client CA signs the certificate of a kubeconfig: the subject's common name is the user and its organization values are the groups, which is how the API server reads one. The signer display.liken.sh/api, and media.liken.sh/api for media-api, sign the client leaf of a pod: the URI SAN spiffe://<domain>/ns/<namespace>/sa/<serviceAccount> names the user system:serviceaccount:<namespace>:<serviceAccount>, in the groups system:serviceaccounts, system:serviceaccounts:<namespace>, and system:authenticated. |

## The document itself

`display-api` serves the OpenAPI document that this page is generated
from at `/v1/display/openapi.json`. This site publishes a copy at
[/docs/reference/openapi.json](/docs/reference/openapi.json). You can
give either one to a client generator.
