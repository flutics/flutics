// Shorthand toolchain modules for app typecheck (every export is any).
declare module 'react';
declare module 'react/jsx-runtime' {
  export namespace JSX {
    type Element = any;
    interface ElementClass { render: any } // DOM classes such as Image have no render()
    interface IntrinsicElements { [n: string]: any }
    interface IntrinsicAttributes { [n: string]: any }
  }
  export const jsx: any;
  export const jsxs: any;
  export const Fragment: any;
}
declare module 'react-dom';
declare module 'react-dom/client';
declare module 'antd';
declare module 'antd/*';
declare module '@ant-design/icons';
declare module 'dayjs';
declare module 'i18next';
declare module 'react-i18next';
declare module '*.css';
declare module '*.svg';
declare module '*.png';
declare module '*.json';
