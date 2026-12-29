import { Component, type ReactNode } from 'react';

// What is loaded on its own and can't be: instead stands where it would, and
// the rest of the page stays.
export class LoadBoundary extends Component<{ instead: ReactNode; onFail?: () => void; children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  componentDidCatch() {
    this.props.onFail?.();
  }
  render() {
    return this.state.failed ? this.props.instead : this.props.children;
  }
}
