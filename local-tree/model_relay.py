"""Local TCP relay. Only configured destinations, no request or credential logging."""
import asyncio
import os
import sys


async def copy(src, dst):
    while data := await asyncio.wait_for(src.read(65536), 600):
        dst.write(data)
        await dst.drain()
    if dst.can_write_eof():
        dst.write_eof()


async def relay(reader, writer):
    upstream = None
    try:
        port = writer.get_extra_info("sockname")[1]
        host, remote = (os.environ["MODEL_HTTP"].rsplit(":", 1)
                        if port == 18686 else (os.environ["MODEL_TLS"], 443))
        peer, upstream = await asyncio.wait_for(asyncio.open_connection(host, int(remote)), 10)
        await asyncio.gather(copy(reader, upstream), copy(peer, writer))
    except (OSError, asyncio.TimeoutError):
        pass
    finally:
        writer.close()
        if upstream:
            upstream.close()


def ports():
    return (18686, 443) if os.getenv("MODEL_HTTP") else (443,)


def ready():
    # Check Linux listening sockets without opening periodic upstream connections.
    with open("/proc/net/tcp", encoding="ascii") as tcp:
        next(tcp)
        rows = (line.split() for line in tcp)
        listening = {int(row[1].split(":")[1], 16) for row in rows if row[3] == "0A"}
    return set(ports()) <= listening


async def main():
    servers = [await asyncio.start_server(relay, "0.0.0.0", port)
               for port in ports()]
    await asyncio.gather(*(server.serve_forever() for server in servers))


if __name__ == "__main__":
    if "--check" in sys.argv:
        sys.exit(0 if ready() else 1)
    asyncio.run(main())
