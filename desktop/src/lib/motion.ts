import type { Transition } from 'framer-motion';

export const SPRING_SNAPPY: Transition = {
  type: 'spring',
  stiffness: 460,
  damping: 34,
  mass: 0.75,
};

export const SPRING_SMOOTH: Transition = {
  type: 'spring',
  stiffness: 340,
  damping: 30,
  mass: 0.85,
};

export const SPRING_GENTLE: Transition = {
  type: 'spring',
  stiffness: 240,
  damping: 26,
  mass: 1.0,
};

export const EASE_EXPO: [number, number, number, number] = [0.16, 1, 0.3, 1];

export const VIEW_TRANSITION = {
  initial: { opacity: 0, y: 8, filter: 'blur(2px)' },
  animate: { opacity: 1, y: 0, filter: 'blur(0px)' },
  exit: { opacity: 0, y: -6, filter: 'blur(2px)' },
  transition: { duration: 0.22, ease: EASE_EXPO },
};

export const LIST_ITEM_VARIANTS = {
  hidden: { opacity: 0, y: 12, scale: 0.985 },
  visible: (i: number) => ({
    opacity: 1,
    y: 0,
    scale: 1,
    transition: {
      ...SPRING_SMOOTH,
      delay: Math.min(i * 0.04, 0.28),
    },
  }),
  exit: {
    opacity: 0,
    scale: 0.97,
    y: -6,
    transition: { duration: 0.16, ease: EASE_EXPO },
  },
};
