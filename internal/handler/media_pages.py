# Local PDF text layer only. Do not pass storage or model credentials to this process.
import io
import json
import logging
import resource
import sys

resource.setrlimit(resource.RLIMIT_AS, (768 << 20, 768 << 20))
resource.setrlimit(resource.RLIMIT_CPU, (45, 45))
sys.path.insert(0, "/opt/media-python")
from pypdf import PdfReader

logging.disable(logging.CRITICAL)
reader = PdfReader(io.BytesIO(sys.stdin.buffer.read()))
pages = []
remaining = 2_000_000
for page in reader.pages:
    try:
        text = page.extract_text() or ""
    except Exception:
        text = ""
    remaining -= len(text)
    if remaining < 0:
        raise ValueError("text too large")
    pages.append(text)
print(json.dumps(pages, ensure_ascii=False))
