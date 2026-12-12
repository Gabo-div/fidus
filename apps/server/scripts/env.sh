# Settings for running the server on this machine. Sourced by dev.sh; .env.dev overrides any of them.
mkdir -p .dev
if [ ! -s .dev/secret.key ]; then
  head -c 32 /dev/urandom | base64 > .dev/secret.key
fi
if [ -f .env.dev ]; then
  set -a
  . ./.env.dev
  set +a
fi
export ASSISTANT_SECRET_KEY="${ASSISTANT_SECRET_KEY:-$(cat .dev/secret.key)}"
export ASSISTANT_DATA_DIR="${ASSISTANT_DATA_DIR:-.dev}"
export ASSISTANT_ADDR="${ASSISTANT_ADDR:-127.0.0.1:8080}"
export ASSISTANT_INSECURE_COOKIES="${ASSISTANT_INSECURE_COOKIES:-true}"
export ASSISTANT_PUBLIC_URL="${ASSISTANT_PUBLIC_URL:-http://localhost:5173}"
