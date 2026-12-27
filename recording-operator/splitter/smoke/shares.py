#!/usr/bin/env python3
"""Writes a model whose parts are fixed shares of the song.

Usage: shares.py <directory>

The smoke check uses it in place of a real model. It takes no time, and
what the splitter has to play is known: half of the song without the first
part. The file is ONNX, which is a protocol buffer, and this script writes
the few fields that it needs, so it needs no package.
"""

import json
import pathlib
import struct
import sys

WINDOW = 343980
SHARES = {"drums": 0.5, "vocals": 0.25}
FLOAT, INT64 = 1, 7


def varint(number):
    encoded = bytearray()
    while number > 127:
        encoded.append(number & 127 | 128)
        number >>= 7
    return bytes([*encoded, number])


def field(tag, value):
    """One field of a message: a number, a text, or another message."""
    if isinstance(value, int):
        return varint(tag << 3) + varint(value)
    if isinstance(value, str):
        value = value.encode()
    return varint(tag << 3 | 2) + varint(len(value)) + value


def tensor(name, kind, dimensions, data):
    sizes = b"".join(field(1, size) for size in dimensions)
    return sizes + field(2, kind) + field(8, name) + field(9, data)


def value(name, dimensions):
    shape = b"".join(field(1, field(1, size)) for size in dimensions)
    return field(1, name) + field(2, field(1, field(1, FLOAT) + field(2, shape)))


def node(operation, inputs, output):
    names = b"".join(field(1, name) for name in inputs)
    return names + field(2, output) + field(4, operation)


count = len(SHARES)
shares = struct.pack(f"<{count}f", *SHARES.values())
graph = (
    field(1, node("Unsqueeze", ["mix", "axis"], "wide"))
    + field(1, node("Mul", ["wide", "shares"], "parts"))
    + field(2, "shares")
    + field(5, tensor("axis", INT64, [1], struct.pack("<q", 1)))
    + field(5, tensor("shares", FLOAT, [1, count, 1, 1], shares))
    + field(11, value("mix", [1, 2, WINDOW]))
    + field(12, value("parts", [1, count, 2, WINDOW]))
)
model = field(1, 8) + field(7, graph) + field(8, field(2, 17))

directory = pathlib.Path(sys.argv[1])
(directory / "shares.onnx").write_bytes(model)
(directory / "model.json").write_text(
    json.dumps(
        {
            "name": "shares",
            "format": "onnx",
            "file": "shares.onnx",
            "sampleRate": 44100,
            "window": WINDOW,
            "parts": [{"name": name, "key": name[0]} for name in SHARES],
        }
    )
)
