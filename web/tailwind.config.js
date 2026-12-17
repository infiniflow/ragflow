const { fontFamily } = require('tailwindcss/defaultTheme');

/** @type {import('tailwindcss').Config} */

module.exports = {
  darkMode: ['selector'],
  content: [
    './src/pages/**/*.tsx',
    './src/components/**/*.tsx',
    './src/layouts/**/*.tsx',
    './src/ee-stub/**/*.{ts,tsx}',
  ],
  theme: {
    container: {
      center: true,
      padding: '2rem',
      screens: {
        '2xl': '1536px',
      },
    },
    screens: {
      sm: '640px',
      md: '768px',
      lg: '1024px',
      xl: '1280px',
      '2xl': '1536px',
      '3xl': '1780px',
      '4xl': '1980px',
    },
    extend: {
      borderWidth: {
        0.5: '0.5px',
      },
      colors: {
        border: 'var(--border-default)',
        input: 'hsl(var(--input))',
        ring: 'hsl(var(--ring))',
        background: 'hsl(var(--background))',
        foreground: 'rgb(var(--text-primary) / <alpha-value>)',

        'text-badge': 'var(--text-badge)',
        'text-title': 'var(--text-title)',
        'text-sub-title': 'var(--text-sub-title)',
        'text-title-invert': 'var(--text-title-invert)',
        'background-header-bar': 'var(--background-header-bar)',
        'background-card': 'var(--background-card)',
        'background-highlight': 'var(--background-highlight)',

        'input-border': 'var(--input-border)',

        /* design colors */
        'bg-title': 'var(--bg-title)',
        'bg-base': 'var(--bg-base)',
        'bg-card': 'var(--bg-card)',
        'bg-component': 'var(--bg-component)',
        'bg-input': 'var(--bg-input)',
        'bg-canvas': {
          DEFAULT: 'rgb(var(--bg-canvas) / <alpha-value>)',
        },
        'bg-list': {
          DEFAULT: 'rgb(var(--bg-list) / <alpha-value>)',
        },
        'text-primary': {
          DEFAULT: 'rgb(var(--text-primary) / <alpha-value>)',
        },
        'text-primary-inverse': {
          DEFAULT: 'rgb(var(--text-primary-inverse) / <alpha-value>)',
        },
        'text-secondary': {
          DEFAULT: 'rgb(var(--text-secondary) / <alpha-value>)',
        },
        'text-secondary-inverse': {
          DEFAULT: 'rgb(var(--text-secondary-inverse) / <alpha-value>)',
        },
        'text-disabled': 'var(--text-disabled)',
        'border-default': 'var(--border-default)',
        'border-accent': 'var(--border-accent)',
        'border-button': 'var(--border-button)',
        'accent-primary': {
          DEFAULT: 'rgb(var(--accent-primary) / <alpha-value>)',
          5: 'rgba(var(--accent-primary) / 0.05)', // 5%
        },
        'bg-accent': 'var(--bg-accent)',
        'state-success': {
          DEFAULT: 'rgb(var(--state-success) / <alpha-value>)',
          5: 'rgba(var(--state-success) / 0.05)', // 5%
        },
        'state-warning': {
          DEFAULT: 'rgb(var(--state-warning) / <alpha-value>)',
          5: 'rgba(var(--state-warning) / 0.05)', // 5%
        },
        'state-error': {
          DEFAULT: 'rgb(var(--state-error) / <alpha-value>)',
          5: 'rgba(var(--state-error) / 0.05)', // 5%
        },
        'team-group': 'var(--team-group)',
        'team-member': 'var(--team-member)',
        'team-department': 'var(--team-department)',
        'bg-member': 'var(--bg-member)',

        primary: {
          DEFAULT: 'hsl(var(--primary))',
          foreground: 'hsl(var(--primary-foreground))',
        },
        destructive: {
          DEFAULT: 'hsl(var(--destructive))',
          foreground: 'hsl(var(--destructive-foreground))',
        },
        muted: {
          DEFAULT: 'hsl(var(--muted))',
          foreground: 'hsl(var(--muted-foreground))',
        },
        accent: {
          DEFAULT: 'hsl(var(--accent))',
          foreground: 'hsl(var(--accent-foreground))',
        },
        popover: {
          DEFAULT: 'hsl(var(--popover))',
          foreground: 'hsl(var(--popover-foreground))',
        },
        sidebar: {
          DEFAULT: 'hsl(var(--sidebar-background))',
          foreground: 'hsl(var(--sidebar-foreground))',
          accent: 'hsl(var(--sidebar-accent))',
          'accent-foreground': 'hsl(var(--sidebar-accent-foreground))',
          border: 'hsl(var(--sidebar-border))',
          ring: 'hsl(var(--sidebar-ring))',
        },
      },
      backgroundImage: {
        'metallic-gradient':
          'linear-gradient(104deg, rgb(var(--text-primary)) 30%, var(--metallic) 50%, rgb(var(--text-primary)) 70%)',
        'accent-gradient': `linear-gradient(1.08deg, rgb(var(--accent-primary)) 0%, #42ffa4 100%)`,
      },
      borderRadius: {
        px: '1px',
        dialog: '1.25rem' /* 20px */,

        '4xl': '1rem' /* 16px */,
        '3xl': '0.75rem' /* 12px */,
        '2xl': '0.625rem' /* 10px */,
        xl: '0.5rem' /* 8px */,
        lg: '0.4375rem' /* 7px */,
        DEFAULT: '0.375rem' /* 6px */,
        sm: '0.3125rem' /* 5px */,
        xs: '0.25rem' /* 4px */,
        '2xs': '0.1875rem' /* 3px */,
        '3xs': '0.125' /* 2px */,
      },
      fontFamily: {
        sans: ['var(--font-sans)', ...fontFamily.sans],
      },
      transitionTimingFunction: {
        'chat-smooth': 'cubic-bezier(0.22, 1, 0.36, 1)',
      },
      keyframes: {
        'accordion-down': {
          from: { height: '0' },
          to: { height: 'var(--radix-accordion-content-height)' },
        },
        'accordion-up': {
          from: { height: 'var(--radix-accordion-content-height)' },
          to: { height: '0' },
        },
        'caret-blink': {
          '0%,70%,100%': { opacity: '1' },
          '20%,50%': { opacity: '0' },
        },
        'spin-reverse': {
          from: { transform: 'rotate(0deg)' },
          to: { transform: 'rotate(-360deg)' },
        },
        'bell-shake': {
          '0%,25%': { transform: 'rotate(0)', transformOrigin: 'center 25% ' },
          '3.125%': { transform: 'rotate(-12.5deg)' },
          '9.375%': { transform: 'rotate(11deg)' },
          '15.625%': { transform: 'rotate(-9.5deg)' },
          '21.875%': { transform: 'rotate(7.5deg)' },
        },
        'chat-message-in': {
          from: { opacity: '0', transform: 'translateY(6px)' },
          to: { opacity: '1', transform: 'translateY(0)' },
        },
        'chat-status-in': {
          from: { opacity: '0', transform: 'translateY(4px)' },
          to: { opacity: '1', transform: 'translateY(0)' },
        },
        'chat-shimmer': {
          '0%': { backgroundPosition: '200% 0' },
          '100%': { backgroundPosition: '-200% 0' },
        },
        'chat-highlight-flash': {
          '0%': {
            boxShadow: '0 0 0 0 rgb(var(--accent-primary) / 0)',
          },
          '25%': {
            boxShadow: '0 0 0 2px rgb(var(--accent-primary) / 0.45)',
          },
          '100%': {
            boxShadow: '0 0 0 0 rgb(var(--accent-primary) / 0)',
          },
        },
        'chat-char-in': {
          from: { opacity: '0' },
          to: { opacity: '1' },
        },
        'chat-logo-breathe': {
          '0%, 100%': {
            opacity: '0.35',
            filter: 'brightness(0.75)',
            transform: 'scale(0.95)',
          },
          '50%': {
            opacity: '1',
            filter: 'brightness(1.2)',
            transform: 'scale(1.04)',
          },
        },
      },
      animation: {
        'accordion-down': 'accordion-down 0.2s ease-out',
        'accordion-up': 'accordion-up 0.2s ease-out',
        'caret-blink': 'caret-blink 1.25s ease-out infinite',
        'spin-reverse': 'spin-reverse 1s linear infinite',
        'bell-shake':
          'bell-shake 2s 1s cubic-bezier(0.33, 1, 0.68, 1) infinite',
        'chat-message-in':
          'chat-message-in 0.2s cubic-bezier(0.22, 1, 0.36, 1) both',
        'chat-status-in':
          'chat-status-in 0.16s cubic-bezier(0.22, 1, 0.36, 1) both',
        'chat-shimmer': 'chat-shimmer 2.2s linear infinite',
        'chat-highlight-flash': 'chat-highlight-flash 1s ease-out',
        'chat-char-in':
          'chat-char-in 0.22s cubic-bezier(0.22, 1, 0.36, 1) both',
        'chat-logo-breathe': 'chat-logo-breathe 1.8s ease-in-out infinite',
      },
    },
  },
  plugins: [
    require('tailwindcss-animate'),
    require('@tailwindcss/line-clamp'),
    require('tailwind-scrollbar'),
    require('@tailwindcss/container-queries'),
    require('@tailwindcss/typography'),
  ],
};
