#!/usr/bin/env python3
"""Bridges a containerized Gateway and the host browser for mail.

  <runtime>/mcp.sock            -> 127.0.0.1:<mcp port>   Gateway calls the MCP server
  127.0.0.1:<attachment port>   -> <runtime>/attachments.sock
                                   the page fetches send attachments from Gateway

<runtime> is bind-mounted into the Gateway container. Both ends stay on this
host: TCP listens on loopback only and the sockets are private to the owner.
"""
import argparse
import asyncio
import os
from pathlib import Path


async def pipe(reader, writer):
    try:
        while data := await reader.read(65536):
            writer.write(data)
            await writer.drain()
    except (ConnectionError, asyncio.CancelledError):
        pass
    finally:
        try:
            writer.close()
            await writer.wait_closed()
        except (ConnectionError, OSError):
            pass


def forward(connect):
    async def handle(reader, writer):
        try:
            upstream_reader, upstream_writer = await connect()
        except OSError:
            writer.close()
            return
        await asyncio.gather(pipe(reader, upstream_writer), pipe(upstream_reader, writer))
    return handle


async def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--runtime', type=Path, required=True)
    parser.add_argument('--mcp-port', type=int, required=True)
    parser.add_argument('--attachment-port', type=int, required=True)
    args = parser.parse_args()
    os.umask(0o077)
    args.runtime.mkdir(parents=True, mode=0o700, exist_ok=True)
    mcp_socket = args.runtime / 'mcp.sock'
    attachment_socket = args.runtime / 'attachments.sock'
    if mcp_socket.exists():
        mcp_socket.unlink()
    to_mcp = await asyncio.start_unix_server(forward(lambda: asyncio.open_connection('127.0.0.1', args.mcp_port)), path=str(mcp_socket))
    os.chmod(mcp_socket, 0o600)
    to_gateway = await asyncio.start_server(forward(lambda: asyncio.open_unix_connection(str(attachment_socket))), '127.0.0.1', args.attachment_port)
    async with to_mcp, to_gateway:
        await asyncio.gather(to_mcp.serve_forever(), to_gateway.serve_forever())


if __name__ == '__main__':
    asyncio.run(main())
