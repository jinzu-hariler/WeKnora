"""Convert Word uploads in an isolated, local LibreOffice worker."""
import io
import subprocess
import tempfile
import zipfile
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

LIMIT = 100 << 20


def convert(body):
    with zipfile.ZipFile(io.BytesIO(body)) as package:
        if "word/document.xml" not in package.namelist():
            raise ValueError("Missing Word document")
        if sum(item.file_size for item in package.infolist()) > 512 << 20:
            raise ValueError("Expanded document too large")
    with tempfile.TemporaryDirectory() as directory:
        work = Path(directory)
        source = work / "upload.docx"
        source.write_bytes(body)
        subprocess.run(
            ["soffice", "-env:UserInstallation=" + (work / "profile").as_uri(),
             "--headless", "--norestore", "--convert-to", "doc:MS Word 97",
             "--outdir", directory, str(source)],
            timeout=60, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        result = work / "upload.doc"
        if not 0 < result.stat().st_size <= LIMIT:
            raise ValueError("Invalid DOC size")
        return result.read_bytes()


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path != "/convert":
            return self.send_error(404)
        self.connection.settimeout(30)
        try:
            size = int(self.headers.get("Content-Length", "0"))
            if not 0 < size <= LIMIT:
                return self.send_error(413)
            body = self.rfile.read(size)
            if len(body) != size:
                return self.send_error(400)
            result = convert(body)
        except subprocess.TimeoutExpired:
            return self.send_error(504)
        except (OSError, ValueError, zipfile.BadZipFile, subprocess.CalledProcessError):
            return self.send_error(422)
        self.send_response(200)
        self.send_header("Content-Type", "application/msword")
        self.send_header("Content-Length", str(len(result)))
        self.end_headers()
        self.wfile.write(result)


if __name__ == "__main__":
    HTTPServer(("0.0.0.0", 8081), Handler).serve_forever()
