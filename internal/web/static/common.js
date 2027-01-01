'use strict';
// Helpers every page uses. Loaded first.
const $ = id => document.getElementById(id);
const el = (tag, props = {}, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e; };
const svg = (tag, attrs = {}) => { const e = document.createElementNS('http://www.w3.org/2000/svg', tag); for (const k in attrs) e.setAttribute(k, attrs[k]); return e; };
const span = s => { s = Math.max(0, Math.round(s)); const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60); return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : m ? `${m}m ${s % 60}s` : `${s}s`; };
const clock = t => t.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
const dayClock = t => `${t.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric' })}, ${clock(t)}`;
const when = t => t.toDateString() === new Date().toDateString() ? clock(t) : dayClock(t);
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;
