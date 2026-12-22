package config

import (
	"fmt"

	"github.com/spf13/viper"
)

type Config struct {
	HTTPHost        string `mapstructure:"http_host"` // the address HTTP listens on
	ServerPort      int    `mapstructure:"server_port"`
	MaxBodyMB       int    `mapstructure:"max_body_mb"` // the largest HTTP request accepted
	DataDir         string `mapstructure:"data_dir"`
	SearchAlgorithm string `mapstructure:"search_algorithm"`
	LSHK            int    `mapstructure:"lsh_k"`
	LSHL            int    `mapstructure:"lsh_l"`
	TCPAddr         string `mapstructure:"tcp_addr"`

	// Zero or less means the default of search.HNSWOptions.
	HNSWM              int `mapstructure:"hnsw_m"`
	HNSWEfConstruction int `mapstructure:"hnsw_ef_construction"`
	HNSWEfSearch       int `mapstructure:"hnsw_ef_search"`
}

var AppConfig Config

func LoadConfig() error {
	viper.SetConfigFile("/etc/vecdb/server_config.json")
	viper.SetConfigType("json")

	//defaults
	viper.SetDefault("http_host", "127.0.0.1") // there is no login, so only this machine
	viper.SetDefault("server_port", 6924)
	viper.SetDefault("max_body_mb", 64)
	viper.SetDefault("data_dir", "data")
	viper.SetDefault("search_algorithm", "exact")
	viper.SetDefault("lsh_k", 10)
	viper.SetDefault("lsh_l", 5)
	viper.SetDefault("hnsw_m", 0)
	viper.SetDefault("hnsw_ef_construction", 0)
	viper.SetDefault("hnsw_ef_search", 0)

	viper.SetDefault("tcp_addr", "127.0.0.1:6925")

	//allow env overrides
	viper.AutomaticEnv()

	//read json config
	if err := viper.ReadInConfig(); err != nil {
		return fmt.Errorf("read config: %v", err)
	}

	//unmarshall into struct

	if err := viper.Unmarshal(&AppConfig); err != nil {
		return fmt.Errorf("decode config:  %w", err)
	}

	fmt.Printf("Loaded Config: %+v\n", AppConfig)
	return nil

}
