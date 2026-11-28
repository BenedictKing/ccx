#!/usr/bin/env bash
# 默认构建并缓存 Web 前端；--copy-only 仅嵌入调用方已构建的 dist。
set -euo pipefail

caller=$PWD
root=$(cd "$(dirname "$0")/.." && pwd)
# 锁跟随进程释放，覆盖缓存判断、Vite 写入、目录发布和调用方的 Go 编译。
if [[ ${1-} != --under-lock ]]; then
  mkdir -p "$root/.cache"
  lock="$root/.cache/embed-frontend.lock"
  command=(bash "$root/scripts/embed-frontend.sh" --under-lock "$@")
  if command -v flock >/dev/null 2>&1; then exec flock "$lock" "${command[@]}"; fi
  if command -v lockf >/dev/null 2>&1; then exec lockf -k "$lock" "${command[@]}"; fi
  # Git for Windows 提供 Perl，但通常没有 flock / lockf 命令。
  exec perl -MFcntl=:flock,F_SETFD -e '
    open(my $lock, ">>", shift) or die "open lock: $!";
    fcntl($lock, F_SETFD, 0) or die "inherit lock: $!";
    flock($lock, LOCK_EX) or die "flock: $!";
    exec { $ARGV[0] } @ARGV or die "exec: $!";
  ' "$lock" "${command[@]}"
fi
shift
cd "$root"
web_dist="$root/frontend/dist"
embed_parent="$root/backend-go/frontend"
embed_dist="$embed_parent/dist"
marker=.source-hash

validate_dist() {
  local dir=$1 refs tag attr asset has_entry=false
  if [[ ! -s "$dir/index.html" || ! -d "$dir/assets" ]]; then
    echo "前端构建产物不完整，请先执行 make frontend-build" >&2
    return 1
  fi

  # Vite 在 HTML 属性中引用入口、modulepreload 和样式，URL 可带查询参数。
  refs=$(tr '\n' ' ' < "$dir/index.html" | tr '<' '\n' |
    sed -nE "s~^([^[:space:]>]+)[[:space:]]+([^>]*[[:space:]])?(src|href)[[:space:]]*=[[:space:]]*['\"](\.?/)?(assets/[^'\"?#]+)([?#][^'\"]*)?['\"].*~\1 \3 \5~p")
  while read -r tag attr asset; do
    [[ -n "$asset" ]] || continue
    if [[ ! -s "$dir/$asset" ]]; then
      echo "index.html 引用的前端资源缺失或为空：$asset" >&2
      return 1
    fi
    if [[ $tag == script && $attr == src && $asset =~ \.m?js$ ]]; then has_entry=true; fi
  done <<< "$refs"
  if [[ $has_entry != true ]]; then
    echo "index.html 缺少构建后的 JavaScript 入口" >&2
    return 1
  fi
}

hash_inputs() {
  local path paths=()
  for path in scripts/embed-frontend.sh .bun-version shared frontend/{src,public,index.html,package.json,bun.lock,bunfig.toml,vite.config.ts,tsconfig*.json,scripts/check-icons.js} \
      frontend/{.env,.env.local,.env.production,.env.production.local,.env.development,.env.test}; do
    if [[ -e "$path" ]]; then paths+=("$path"); fi
  done
  {
    printf '%s\0' "$bun_version" "$node_version" "${NODE_ENV+NODE_ENV=$NODE_ENV}" \
      "${APP_UI_LANGUAGE+APP_UI_LANGUAGE=$APP_UI_LANGUAGE}"
    for path in "${!VITE_@}"; do printf '%s=%s\0' "$path" "${!path}"; done
    find "${paths[@]}" -type f -exec "${sha[@]}" {} + | LC_ALL=C sort
  } | "${sha[@]}" | cut -d' ' -f1
}

# 用相对路径校验整个输出树，也包括 HTML 没有直接引用的懒加载 chunk。
hash_dist() (
  cd "$1" || exit 1
  find . -type f ! -path "./$marker" -exec "${sha[@]}" {} + |
    LC_ALL=C sort | "${sha[@]}" | cut -d' ' -f1
)

# 同一文件系统上暂存。一旦写入进程意外退出，下一个持锁者可以回滚未完成的替换。
stage="$embed_parent/.embed-stage"
cleanup() {
  if [[ -d "$stage/old/dist" && ! -e "$embed_dist" ]]; then
    mv "$stage/old/dist" "$embed_parent/" || return 1
  fi
  rm -rf "$stage"
}
if [[ -d "$stage" ]]; then cleanup; fi

publish_dist() (
  validate_dist "$web_dist"
  local source_output copied_output
  source_output=$(hash_dist "$web_dist")
  mkdir -p "$embed_parent"
  mkdir "$stage"
  trap cleanup EXIT
  trap 'exit 1' HUP INT TERM
  mkdir "$stage/dist" "$stage/old"
  cp -R "$web_dist/." "$stage/dist/"
  rm -f "$stage/dist/$marker"
  validate_dist "$stage/dist"
  copied_output=$(hash_dist "$stage/dist")
  if [[ "$copied_output" != "$source_output" || "$copied_output" != "${2:-$source_output}" ||
      "$copied_output" != "$(hash_dist "$web_dist")" ]]; then
    echo "复制期间前端产物已变化，请重试" >&2
    exit 1
  fi
  if [[ $# -gt 0 ]]; then
    printf '%s %s\n' "$1" "$copied_output" > "$stage/dist/$marker"
  elif [[ $mode == --prebuilt && -f "$embed_dist/$marker" ]]; then
    local cached_source cached_output
    if read -r cached_source cached_output < "$embed_dist/$marker" && [[ $cached_output == "$copied_output" ]]; then
      cp "$embed_dist/$marker" "$stage/dist/$marker"
    fi
  fi
  if [[ -d "$embed_dist" ]]; then mv "$embed_dist" "$stage/old/"; fi
  mv "$stage/dist" "$embed_parent/"
  echo "已复制并校验前端构建产物"
)

if command -v sha256sum >/dev/null 2>&1; then sha=(sha256sum); else sha=(shasum -a 256); fi

build_and_embed() {
  local bun_version node_version source_hash cached_source cached_output
  bun_version=$(bun --version)
  node_version=$(node --version)
  source_hash=$(hash_inputs)
  if [[ -f "$embed_dist/$marker" ]] && read -r cached_source cached_output < "$embed_dist/$marker" &&
      [[ "$source_hash" == "$cached_source" && -n "$cached_output" ]]; then
    if [[ -s "$embed_dist/index.html" && -d "$embed_dist/assets" && "$(hash_dist "$embed_dist")" == "$cached_output" ]]; then
      echo "前端未变更，跳过构建"
      return 0
    fi
    if [[ -d "$web_dist" && "$(hash_dist "$web_dist")" == "$cached_output" ]]; then
      echo "从已验证的前端产物恢复嵌入目录"
      publish_dist "$source_hash" "$cached_output"
      return 0
    fi
  fi

  echo "构建前端..."
  (cd frontend && bun run build)
  if [[ "$source_hash" != "$(hash_inputs)" ]]; then
    echo "构建期间前端输入已变化，请重试" >&2
    return 1
  fi
  publish_dist "$source_hash"
}

mode=build
if [[ $# -gt 0 && $1 != -- ]]; then mode=$1; shift; fi
if [[ $# -gt 0 ]]; then
  [[ $1 == -- && $# -ge 2 ]] || { echo "用法：$0 [模式] [-- 命令 参数...]" >&2; exit 2; }
  shift
fi
case "$mode" in
  build) build_and_embed ;;
  --copy-only) publish_dist ;;
  --prebuilt)
    if [[ -d "$web_dist" ]]; then
      publish_dist
    else
      validate_dist "$embed_dist"
      if [[ -f "$embed_dist/$marker" ]]; then
        read -r _ cached_output < "$embed_dist/$marker"
        # 旧版标记只有源码摘要，仍可按预构建产物校验入口。
        if [[ -n "$cached_output" && "$(hash_dist "$embed_dist")" != "$cached_output" ]]; then
          echo "嵌入产物校验失败，请先执行 make embed-frontend" >&2
          exit 1
        fi
      fi
    fi ;;
  --web-only) (cd frontend && bun run build) ;;
  *) echo "未知嵌入模式：$mode" >&2; exit 2 ;;
esac
if [[ $# -gt 0 ]]; then cd "$caller"; exec "$@"; fi
