#!/usr/bin/env bash
# 在临时目录重现缓存、资源丢失以及只复制预构建产物的调用。
set -euo pipefail
cd "$(dirname "$0")/.."
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture"/{scripts,bin,frontend,backend-go,shared}
cp scripts/embed-frontend.sh "$fixture/scripts/"
cp backend-go/Makefile backend-go/build.sh "$fixture/backend-go/"
cp Makefile "$fixture/"
cd "$fixture"
export PATH="$PWD/bin:$PATH"

cat > bin/bun <<'STUB'
#!/usr/bin/env bash
set -eu
if [[ -e ../forbid-bun || -e forbid-bun ]]; then exit 99; fi
if [[ $1 == --version ]]; then echo 1; exit; fi
[[ $* == "run build" ]]
printf '%s\n' "${NODE_ENV-}" >> ../builds
if [[ -e ../slow-build ]]; then
  mkdir ../building
  trap 'rmdir ../building' EXIT
  sleep 0.5
fi
mkdir -p dist/assets
printf '%s\n' '<script src="/assets/app.js?v=1"></script>' > dist/index.html
printf '%s\n' "${NODE_ENV-}" > dist/assets/app.js
echo lazy > dist/assets/lazy.js
echo public > dist/.hidden
STUB
chmod +x bin/bun
embed=backend-go/frontend/dist
export NODE_ENV=development
make embed-frontend
make embed-frontend
[[ $(wc -l < builds) -eq 1 ]]
export NODE_ENV=production
make embed-frontend
[[ $(wc -l < builds) -eq 2 && $(cat "$embed/assets/app.js") == production ]]
rm "$embed/assets/app.js"
make embed-frontend
[[ $(wc -l < builds) -eq 2 && -s "$embed/assets/app.js" ]]
rm "$embed/assets/lazy.js" frontend/dist/assets/lazy.js
make embed-frontend
[[ $(wc -l < builds) -eq 3 && -s "$embed/assets/lazy.js" ]]
echo change > shared/model.ts
make embed-frontend
[[ $(wc -l < builds) -eq 4 ]]

# 两个冷缓存调用只构建一次，并且 Make 的 Go 编译期间不会切换嵌入目录。
wait_for_file() {
  for ((i=0; i<200; i++)); do
    [[ -e $1 ]] && return 0
    sleep 0.05
  done
  echo "等待超时：$1" >&2
  return 1
}
touch slow-build
export VITE_TEST_SETTING=overlap
make embed-frontend & first=$!
wait_for_file building
make embed-frontend & second=$!
wait "$first"
wait "$second"
[[ $(wc -l < builds) -eq 5 ]]
rm slow-build

cat > bin/go <<'STUB'
#!/usr/bin/env bash
set -eu
[[ $1 == build && $(cat frontend/dist/assets/app.js) == production ]]
touch ../compiling
for ((i=0; i<200; i++)); do [[ -e ../writer-started ]] && break; sleep 0.05; done
[[ -e ../writer-started ]]
sleep 0.4
[[ $(cat frontend/dist/assets/app.js) == production ]]
STUB
chmod +x bin/go
make build & first=$!
wait_for_file compiling
(touch writer-started; NODE_ENV=development make embed-frontend) & second=$!
wait "$first"
wait "$second"
[[ $(cat "$embed/assets/app.js") == development ]]
make embed-frontend
[[ $(wc -l < builds) -eq 7 ]]

# 模拟发布在两次 rename 之间被强制中止，下一次调用先找回有效嵌入树。
bash scripts/embed-frontend.sh --prebuilt
[[ -s "$embed/.source-hash" ]]
parent=backend-go/frontend
mkdir -p "$parent/.embed-stage/old"
mv "$embed" "$parent/.embed-stage/old/"
make embed-frontend
[[ $(wc -l < builds) -eq 7 && ! -e "$parent/.embed-stage" ]]
mv frontend/dist frontend/saved-dist
echo damaged > "$embed/assets/lazy.js"
if bash scripts/embed-frontend.sh --prebuilt; then exit 1; fi
cp "$embed/.source-hash" complete-marker
cut -d' ' -f1 complete-marker > "$embed/.source-hash"
cp frontend/saved-dist/assets/lazy.js "$embed/assets/lazy.js"
bash scripts/embed-frontend.sh --prebuilt
mv complete-marker "$embed/.source-hash"
rm "$embed/assets/lazy.js"
mv frontend/saved-dist frontend/dist
make embed-frontend
[[ $(wc -l < builds) -eq 7 && $(cat "$embed/assets/lazy.js") == lazy ]]

# 验证独立入口可在无 Bun 的环境下接受已有产物，且不会继承目标缓存。
touch forbid-bun "$embed/obsolete"
make -C backend-go copy-frontend
[[ -f "$embed/.hidden" && ! -e "$embed/obsolete" && ! -e "$embed/.source-hash" ]]
# 源码 HTML、占位 HTML 和缺失的 Vite 入口均不得替换上一份有效产物。
cp frontend/dist/index.html good.html
for html in '<script type="module" src="/src/main.ts"></script>' '<div id="app"></div>' '<script data-src="/assets/app.js"></script>'; do
  echo "$html" > frontend/dist/index.html
  if make -C backend-go copy-frontend; then exit 1; fi
  cmp good.html "$embed/index.html"
done
cp good.html frontend/dist/index.html
rm frontend/dist/assets/app.js
if make -C backend-go copy-frontend; then exit 1; fi
cat > bin/go <<'STUB'
#!/usr/bin/env bash
touch unexpected-go-call
exit 1
STUB
chmod +x bin/go
if bash backend-go/build.sh; then exit 1; fi
[[ ! -e backend-go/unexpected-go-call ]]
[[ $(cat "$embed/assets/app.js") == production ]]
echo "前端嵌入回归通过"
