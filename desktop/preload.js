'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const INCOMING = new Set([
  'state:update',
  'sessions:update',
  'chat:event',
  'chat:running',
  'chat:done',
  'chat:error',
  'permission:request',
  'permission:cancel',
  'app:log',
  'app:fatal',
  'window:maximized',
]);

function subscribe(channel, callback) {
  if (!INCOMING.has(channel) || typeof callback !== 'function') return () => {};
  const handler = (_event, payload) => callback(payload);
  ipcRenderer.on(channel, handler);
  return () => ipcRenderer.removeListener(channel, handler);
}

contextBridge.exposeInMainWorld('zynx', {
  getState: () => ipcRenderer.invoke('app:state'),
  sendMessage: (text) => ipcRenderer.invoke('chat:send', text),
  cancel: () => ipcRenderer.invoke('chat:cancel'),
  newSession: () => ipcRenderer.invoke('sessions:new'),
  loadSession: (id) => ipcRenderer.invoke('sessions:load', id),
  deleteSession: (id) => ipcRenderer.invoke('sessions:delete', id),
  renameSession: (id, title) => ipcRenderer.invoke('sessions:rename', { id, title }),
  setMode: (mode) => ipcRenderer.invoke('mode:set', mode),
  chooseProject: () => ipcRenderer.invoke('project:choose'),
  respondPermission: (id, answer) => ipcRenderer.invoke('permission:respond', { id, answer }),
  authStatus: () => ipcRenderer.invoke('auth:status'),
  login: (email, password) => ipcRenderer.invoke('auth:login', { email, password }),
  register: (name, email, password) => ipcRenderer.invoke('auth:register', { name, email, password }),
  saveToken: (token) => ipcRenderer.invoke('auth:save-token', token),
  logout: () => ipcRenderer.invoke('auth:logout'),
  openCli: (args) => ipcRenderer.invoke('cli:open', args),
  openExternal: (url) => ipcRenderer.invoke('external:open', url),
  windowMinimize: () => ipcRenderer.send('window:minimize'),
  windowMaximize: () => ipcRenderer.send('window:maximize'),
  windowClose: () => ipcRenderer.send('window:close'),
  on: subscribe,
});
