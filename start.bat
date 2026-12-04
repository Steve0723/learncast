@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo.
echo   教程站启动中...
echo   浏览器访问 http://localhost:8080
echo   按 Ctrl+C 停止服务
echo.
video-site.exe -addr :8080
pause
