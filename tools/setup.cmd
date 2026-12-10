@echo off
rem Starts tools\setup.ps1; works when script execution is disabled for this user. See README.md.
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0setup.ps1" %*
