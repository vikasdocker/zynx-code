'use strict';
const fs = require('fs');
const path = require('path');

function createWorkspace(root) {
  const absRoot = path.resolve(root);
  const realRoot = fs.existsSync(absRoot) ? fs.realpathSync.native(absRoot) : absRoot;
  return {
    root: realRoot,
    resolve(p) {
      const abs = path.resolve(realRoot, String(p == null || p === '' ? '.' : p));
      if (abs !== realRoot && !abs.startsWith(realRoot + path.sep)) {
        throw new Error(`Path escapes the project directory: ${p}`);
      }
      // Symlink protection: realpath of the nearest existing ancestor must stay inside the project.
      let probe = abs;
      while (!fs.existsSync(probe)) {
        const parent = path.dirname(probe);
        if (parent === probe) break;
        probe = parent;
      }
      let realProbe;
      try { realProbe = fs.realpathSync.native(probe); } catch { realProbe = probe; }
      if (realProbe !== realRoot && !realProbe.startsWith(realRoot + path.sep)) {
        throw new Error(`Path resolves outside the project directory (symlink): ${p}`);
      }
      return abs;
    },
    rel(abs) { return path.relative(realRoot, abs) || '.'; },
  };
}

module.exports = { createWorkspace };
