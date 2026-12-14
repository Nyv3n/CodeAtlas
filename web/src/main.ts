import '@webmcp-kit/ui/styles/tokens.css';
import '@webmcp-kit/ui/styles/base.css';
import '@webmcp-kit/ui/styles/components.css';
import { mount } from 'svelte';
import App from './App.svelte';

const target = document.getElementById('app');
if (!target) {
  throw new Error('missing #app element');
}

export default mount(App, { target });
