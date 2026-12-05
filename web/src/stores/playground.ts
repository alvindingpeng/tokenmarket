import { create } from 'zustand';

interface PlaygroundState {
    preselectedModel: string;
    setPreselectedModel: (model: string) => void;
}

export const usePlaygroundStore = create<PlaygroundState>((set) => ({
    preselectedModel: '',
    setPreselectedModel: (model) => set({ preselectedModel: model }),
}));
