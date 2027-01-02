"""The broker of a smoke script: one retained message, and a file for what a program publishes.

Usage: broker.py <topic> <video> <size> <milliseconds> <file>

It prints its port. A worker reads the retained message of its video from the topic. Each message
that a program publishes becomes a line of the file: its topic, a space, and its text.
"""

import json, socket, struct, sys

topic, path, size, duration, published = sys.argv[1:]
payload = json.dumps({"path": path, "size": int(size), "durationMs": int(duration)}).encode()


def length(n):
    out = bytearray()
    while True:
        digit, n = n % 128, n // 128
        out.append(digit | (0x80 if n else 0))
        if not n:
            return bytes(out)


def packet(first, body):
    return bytes([first]) + length(len(body)) + body


def read(conn):
    first = conn.recv(1)
    if not first:
        return None, None
    n, shift = 0, 0
    while True:
        digit = conn.recv(1)[0]
        n += (digit & 0x7F) << shift
        shift += 7
        if not digit & 0x80:
            break
    body = b""
    while len(body) < n:
        body += conn.recv(n - len(body))
    return first[0], body


server = socket.socket()
server.bind(("127.0.0.1", 0))
server.listen()
print(server.getsockname()[1], flush=True)
while True:
    conn, _ = server.accept()
    with conn:
        while True:
            first, body = read(conn)
            if first is None:
                break
            kind = first & 0xF0
            if kind == 0x10:
                conn.sendall(packet(0x20, b"\x00\x00"))
            elif kind == 0x80:
                conn.sendall(packet(0x90, body[:2] + b"\x00"))
                filter_length = struct.unpack(">H", body[2:4])[0]
                if body[4:4 + filter_length].decode() == topic:
                    name = topic.encode()
                    conn.sendall(packet(0x31, struct.pack(">H", len(name)) + name + payload))
            elif kind == 0x30:
                end = 2 + struct.unpack(">H", body[:2])[0]
                text = body[end:]
                if first & 0x06:
                    conn.sendall(packet(0x40, text[:2]))
                    text = text[2:]
                with open(published, "ab") as file:
                    file.write(body[2:end] + b" " + text + b"\n")
            elif kind == 0xA0:
                conn.sendall(packet(0xB0, body[:2]))
            elif kind == 0xC0:
                conn.sendall(packet(0xD0, b""))
            elif kind == 0xE0:
                break
