@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"
if not exist .env copy .env.example .env >nul
if not exist reports mkdir reports
if not exist photos mkdir photos
del /q reports\finished.txt 2>nul

docker info >nul 2>&1
if errorlevel 1 (
  echo Docker Desktop is not running. Start it, then run this file again.
  echo docker-not-running> reports\finished.txt
  pause
  exit /b 1
)

echo [1/3] Build and start containers. The first run downloads several files.
docker compose up -d --build --wait > reports\build.log 2>&1
if errorlevel 1 goto failed

echo [2/3] Unit tests
docker compose run --rm --build test > reports\gotest.log 2>&1
if errorlevel 1 goto failed

echo [3/3] End-to-end check
docker compose exec -T api verify
if errorlevel 1 goto failed

docker compose ps -a > reports\containers.txt 2>&1
docker version > reports\docker_version.txt 2>&1
echo ok> reports\finished.txt
echo.
echo Completed. Results are in the reports folder.
if not defined NO_PAUSE pause
exit /b 0

:failed
docker compose ps -a > reports\containers.txt 2>&1
docker compose logs --no-color --tail 100 > reports\container_logs.txt 2>&1
echo failed> reports\finished.txt
echo.
echo Failed. See the reports folder.
pause
exit /b 1
