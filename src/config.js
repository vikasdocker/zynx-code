'use strict';
const fs = require('fs');
const path = require('path');
const os = require('os');

const CONFIG_DIR = path.join(os.homedir(), '.zynx');
const CONFIG_FILE = path.join(CONFIG_DIR, 'config.json');
const SESSION_DIR = path.join(CONFIG_DIR, 'sessions');

const DEFAULT_API = 'https://zynx.blueflutex.in';

function loadConfig() {
  try { return JSON.parse(fs.readFileSync(CONFIG_FILE, 'utf8')); } catch { return {}; }
}
function saveConfig(cfg) {
  fs.mkdirSync(CONFIG_DIR, { recursive: true });
  const tmp = CONFIG_FILE + '.tmp';
  fs.writeFileSync(tmp, JSON.stringify(cfg, null, 2) + '\n', { mode: 0o600 });
  fs.renameSync(tmp, CONFIG_FILE);
}
function apiBase() {
  return (process.env.ZYNX_API_URL || loadConfig().apiUrl || DEFAULT_API).replace(/\/+$/, '');
}
function apiToken() {
  return process.env.ZYNX_API_TOKEN || loadConfig().token || '';
}
function configDir() { return CONFIG_DIR; }
function sessionDir() {
  fs.mkdirSync(SESSION_DIR, { recursive: true });
  return SESSION_DIR;
}

module.exports = { loadConfig, saveConfig, apiBase, apiToken, configDir, sessionDir, CONFIG_FILE, CONFIG_DIR, DEFAULT_API };
