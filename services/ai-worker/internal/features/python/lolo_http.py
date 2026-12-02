"""Read an owner-authorized public URL from the active IRC question."""
import http.client
import socket
from urllib.parse import urlencode


def get(url: str) -> bytes:
    connection = http.client.HTTPConnection("localhost", timeout=8)
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as sock:
        sock.settimeout(8)
        sock.connect("/run/lolo-fetch.sock")
        connection.sock = sock
        connection.request("GET", "/fetch?" + urlencode({"url": url}))
        response = connection.getresponse()
        if response.status == 413:
            raise ValueError("The response exceeds the 32 MiB whole-file limit")
        if response.status != 200:
            raise ValueError("URL could not be read or was not authorized")
        return response.read()
